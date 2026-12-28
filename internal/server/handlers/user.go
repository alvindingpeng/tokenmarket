package handlers

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/server/auth"
	"github.com/alvindingpeng/switchyard/internal/server/middleware"
	"github.com/alvindingpeng/switchyard/internal/server/resp"
	"github.com/alvindingpeng/switchyard/internal/server/router"
	"github.com/charmbracelet/log"
	"github.com/gin-gonic/gin"
)

func init() {
	// 公开端点: 登录与注册; 注册默认由设置项关闭。
	router.NewGroupRouter("/api/v1/user").
		Use(middleware.RequireJSON()).
		AddRoute(
			router.NewRoute("/login", http.MethodPost).
				Handle(login),
		).
		AddRoute(
			router.NewRoute("/register", http.MethodPost).
				Handle(registerUser),
		).
		AddRoute(
			router.NewRoute("/register-reseller", http.MethodPost).
				Handle(registerReseller),
		).
		AddRoute(
			router.NewRoute("/email-code", http.MethodPost).
				Handle(sendEmailCode),
		).
		AddRoute(
			router.NewRoute("/forgot-password", http.MethodPost).
				Handle(forgotPassword),
		)
	router.NewGroupRouter("/api/v1/user").
		AddRoute(
			router.NewRoute("/register-config", http.MethodGet).
				Handle(registerConfig),
		)
	// 登录态端点: 本人账户操作。
	router.NewGroupRouter("/api/v1/user").
		Use(middleware.Auth()).
		Use(middleware.RequireJSON()).
		AddRoute(
			router.NewRoute("/change-password", http.MethodPost).
				Handle(changePassword),
		).
		AddRoute(
			router.NewRoute("/change-username", http.MethodPost).
				Handle(changeUsername),
		).
		AddRoute(
			router.NewRoute("/timezone", http.MethodPost).
				Handle(changeTimezone),
		).
		AddRoute(
			router.NewRoute("/status", http.MethodGet).
				Handle(status),
		).
		AddRoute(
			router.NewRoute("/logout", http.MethodPost).
				Handle(logout),
		)
	// 管理后台: 用户管理仅管理员可用(含重置密码)。
	// 写操作(建号/改号/重置密码/删号, 其中改号含余额调整)统一要求 step-up 二次确认,
	// /list 只读不设闸。
	router.NewGroupRouter("/api/v1/user/manage").
		Use(middleware.Auth()).
		Use(middleware.RequireJSON()).
		AddRoute(
			router.NewRoute("/list", http.MethodGet).
				Allow(model.RoleAdmin).
				Handle(listUsers),
		).
		AddRoute(
			router.NewRoute("/create", http.MethodPost).
				Use(middleware.RequireStepUp()).
				Allow(model.RoleAdmin).
				Handle(createUser),
		).
		AddRoute(
			router.NewRoute("/update", http.MethodPost).
				Use(middleware.RequireStepUp()).
				Allow(model.RoleAdmin).
				Handle(updateUser),
		).
		AddRoute(
			router.NewRoute("/reset-password", http.MethodPost).
				Use(middleware.RequireStepUp()).
				Allow(model.RoleAdmin).
				Handle(resetPassword),
		).
		AddRoute(
			router.NewRoute("/delete/:id", http.MethodDelete).
				Use(middleware.RequireStepUp()).
				Allow(model.RoleAdmin).
				Handle(deleteUser),
		)
}

func login(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var user model.UserLogin
	if err := c.ShouldBindJSON(&user); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	// 登录防爆破: 按 IP+账号 两个维度独立度量, 任一超限即拒绝, 避免凭据填充与 IP 绕行。
	if err := op.VerifyTurnstile(c.Request.Context(), user.TurnstileToken, c.ClientIP()); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	keyIP := "ip:" + c.ClientIP()
	keyUser := "u:" + user.Username
	if retryAfter, ok := auth.LoginAllowed(keyIP); !ok {
		c.Header("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
		resp.Error(c, http.StatusTooManyRequests, "login throttled, try again later")
		return
	}
	if retryAfter, ok := auth.LoginAllowed(keyUser); !ok {
		c.Header("Retry-After", strconv.Itoa(int(retryAfter.Seconds())))
		resp.Error(c, http.StatusTooManyRequests, "login throttled, try again later")
		return
	}
	account, err := op.UserVerify(user.Username, user.Password)
	if err != nil {
		auth.LoginFailure(keyIP)
		auth.LoginFailure(keyUser)
		resp.Error(c, http.StatusUnauthorized, resp.ErrUnauthorized)
		return
	}
	// 信任设备凭据由浏览器自动携带(HttpOnly), 只可能来自这台机器上一次"信任本机"的成功登录。
	trustedToken, _ := c.Cookie(model.TrustedDeviceCookieName)
	account, usedTrustDevice, err := op.UserTOTPLoginWithTrust(account, user.TOTPCode, trustedToken)
	if err != nil {
		auth.LoginFailure(keyIP)
		auth.LoginFailure(keyUser)
		if err == op.ErrTOTPThrottled {
			c.Header("Retry-After", "300")
			resp.Error(c, http.StatusTooManyRequests, err.Error())
			return
		}
		resp.Error(c, http.StatusUnauthorized, err.Error())
		return
	}
	auth.LoginSuccess(keyIP)
	auth.LoginSuccess(keyUser)
	// 维护模式: 开启后只放行管理员, 其余登录一律拒绝并返回维护提示。
	if maintenance, _ := op.SettingGetBool(model.SettingKeyMaintenanceMode); maintenance && account.Role != model.RoleAdmin {
		notice, _ := op.SettingGetString(model.SettingKeyMaintenanceNotice)
		if notice == "" {
			notice = "service under maintenance"
		}
		resp.Error(c, http.StatusServiceUnavailable, notice)
		return
	}
	token, maxAge, err := auth.GenerateJWTToken(account, user.Expire)
	if err != nil {
		resp.Error(c, http.StatusInternalServerError, resp.ErrInternalServer)
		return
	}
	// Secure 跟随实际协议: 上了 TLS 就只允许 HTTPS 回传, 隧道/内网 http 访问则保持可用。
	// 恒为 false 会让会话 cookie 在明文链路上也能被读走, 恒为 true 又会让 http 访问直接登不上。
	c.SetCookie("auth", token, maxAge, "/", "", requestIsHTTPS(c), true)
	// 信任设备的两种结果:
	//   1. 本次是靠信任凭据免码进来的 → 按**服务端**记录的剩余寿命续期, 不做滑动延长
	//      (滑动过期会让一台十年不换的机器永远免码, 30 天的承诺就名存实亡);
	//   2. 本次验了码且用户勾了"信任本机" → 签发新凭据。
	// 注意第二种只在真的验过码时成立: 排除"已靠信任免码又要求再签发一张"这种无意义叠加。
	if usedTrustDevice {
		if device, ok := op.TrustedDeviceVerify(account.ID, trustedToken); ok {
			remaining := int(time.Until(device.ExpiresAt).Seconds())
			if remaining > 0 {
				setTrustedDeviceCookie(c, trustedToken, remaining)
			}
		}
	} else if user.TrustDevice && account.TOTPEnabled && strings.TrimSpace(user.TOTPCode) != "" {
		if newToken, device, issueErr := op.TrustedDeviceIssue(account.ID, c.Request.UserAgent(), c.ClientIP()); issueErr == nil {
			setTrustedDeviceCookie(c, newToken, int(time.Until(device.ExpiresAt).Seconds()))
		} else {
			// 签发失败不让登录失败: 用户这次本来就已经验过码, 只是下次要再输一次。
			log.Warnf("issue trusted device failed: user=%d err=%v", account.ID, issueErr)
		}
	}
	view := account.View()
	// 默认管理员未改密时在登录响应里点名: 前端据此弹"先改密"引导, 后端同时强制收口(见 RequirePasswordChanged)。
	view.MustChangePassword = account.Role == model.RoleAdmin && !op.AdminDefaultPasswordChanged()
	resp.Success(c, view)
}

// logout 服务端登出: 自增 TokenVersion 使当前令牌立即失效 (同时也会清掉此账号其他端的登录态)。
// 若需要"只退本端不踢其他端", 客户端自行清 cookie 即可; 服务端登出是轻量安全手段而非 multi-tenant 方案。
func logout(c *gin.Context) {
	userID, _ := middleware.CurrentUser(c)
	if err := op.UserBumpTokenVersion(userID); err != nil {
		resp.Error(c, http.StatusInternalServerError, resp.ErrInternalServer)
		return
	}
	c.SetCookie("auth", "", -1, "/", "", false, true)
	audit(c, "user.logout", "", "")
	resp.Success(c, "logged out")
}

// registerConfig 返回注册开关, 供登录页决定是否展示注册入口; 不泄露其他设置。
func registerConfig(c *gin.Context) {
	userEnabled, _ := op.SettingGetBool(model.SettingKeyRegisterUserEnabled)
	resellerEnabled, _ := op.SettingGetBool(model.SettingKeyRegisterResellerEnabled)
	// approval_required 决定注册成功后提示"请登录"还是"等待审批": 此前漏发, 前端恒走前者。
	approvalRequired, _ := op.SettingGetBool(model.SettingKeyRegisterApproval)
	// 站点文案(名称/描述/联系方式)不在这里下发: 那是 /api/v1/site/config 的职责,
	// 两处都发同一个值只会让前端出现两个数据来源。
	turnstileEnabled, turnstileSiteKey := op.TurnstilePublicConfig()
	resp.Success(c, gin.H{
		"user_enabled":       userEnabled,
		"reseller_enabled":   resellerEnabled,
		"approval_required":  approvalRequired,
		"turnstile_enabled":  turnstileEnabled,
		"turnstile_site_key": turnstileSiteKey,
	})
}

// registerUser 用户注册; 角色固定为 user, 注册开关默认关闭。
func registerUser(c *gin.Context) {
	register(c, model.RoleUser, model.SettingKeyRegisterUserEnabled)
}

// registerReseller 渠道商注册; 走独立端点, 不接受请求体自报角色, 防提权。
func registerReseller(c *gin.Context) {
	register(c, model.RoleReseller, model.SettingKeyRegisterResellerEnabled)
}

func register(c *gin.Context, role model.Role, switchKey model.SettingKey) {
	enabled, err := op.SettingGetBool(switchKey)
	if err != nil || !enabled {
		resp.Error(c, http.StatusForbidden, "registration is disabled")
		return
	}
	var req model.UserRegister
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	// 注册硬性要求: 密码输入两遍且不短于 8 位, 邮箱必填且验证码校验通过。
	if len(req.Password) < model.PasswordMinLen {
		resp.Error(c, http.StatusBadRequest, fmt.Sprintf("password must be at least %d characters", model.PasswordMinLen))
		return
	}
	if req.Password != req.PasswordConfirm {
		resp.Error(c, http.StatusBadRequest, "passwords do not match")
		return
	}
	if !model.ValidEmail(req.Email) {
		resp.Error(c, http.StatusBadRequest, "invalid email")
		return
	}
	if err := op.VerifyTurnstile(c.Request.Context(), req.TurnstileToken, c.ClientIP()); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := op.ValidateEmailDomain(req.Email); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := op.CheckRegisterIPRateLimit(c.ClientIP()); err != nil {
		resp.Error(c, http.StatusTooManyRequests, err.Error())
		return
	}
	if err := op.EmailCodeVerify(c.Request.Context(), req.Email, model.EmailCodePurposeRegister, req.EmailCode); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	status := model.StatusActive
	if approvalRequired, _ := op.SettingGetBool(model.SettingKeyRegisterApproval); approvalRequired {
		status = model.StatusPending
	}
	account, err := op.UserCreateWithIP(req.Username, req.Email, req.Password, role, status, c.ClientIP())
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	op.RecordRegisterIP(c.ClientIP())
	if err := op.ReferralBindOnRegisterWithIP(account.ID, req.InviteCode, c.ClientIP()); err != nil {
		log.Warnf("referral bind failed for user %d: %v", account.ID, err)
	}
	resp.Success(c, gin.H{"id": account.ID, "username": account.Username, "status": account.Status})
}

// sendEmailCode 发送邮箱验证码(注册/找回密码共用); 按邮箱+IP 双维度限流防轰炸。
func sendEmailCode(c *gin.Context) {
	var req model.UserEmailCode
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	if err := op.VerifyTurnstile(c.Request.Context(), req.TurnstileToken, c.ClientIP()); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	if req.Purpose == model.EmailCodePurposeRegister {
		if err := op.ValidateEmailDomain(req.Email); err != nil {
			resp.Error(c, http.StatusBadRequest, err.Error())
			return
		}
	}
	if err := op.EmailCodeSend(c.Request.Context(), req.Email, req.Purpose, c.ClientIP()); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, "code sent")
}

// forgotPassword 找回密码: 邮箱验证码通过后重设密码, 旧会话全部吊销。
func forgotPassword(c *gin.Context) {
	var req model.UserForgotPassword
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	if err := op.VerifyTurnstile(c.Request.Context(), req.TurnstileToken, c.ClientIP()); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Password) < model.PasswordMinLen {
		resp.Error(c, http.StatusBadRequest, fmt.Sprintf("password must be at least %d characters", model.PasswordMinLen))
		return
	}
	if req.Password != req.PasswordConfirm {
		resp.Error(c, http.StatusBadRequest, "passwords do not match")
		return
	}
	if err := op.EmailCodeVerify(c.Request.Context(), req.Email, model.EmailCodePurposeReset, req.EmailCode); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := op.UserForgotPassword(req.Email, req.Password); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, "password reset successfully")
}

func changePassword(c *gin.Context) {
	var user model.UserChangePassword
	if err := c.ShouldBindJSON(&user); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	if err := op.UserChangePassword(userID, user.OldPassword, user.NewPassword); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	// 默认管理员(初始 admin/admin)改密即解除"未完成部署"标记: 此后管理面不再被强制跳转改密。
	// 只认初始账号 admin 本身改密, 不认"任意管理员改密": 否则新建的第二个管理员改一次密,
	// 就会把仍持有公开默认口令的 admin/admin 账号解禁(初始凭据写在文档里, 等于公开后门重新敞开)。
	if username := c.GetString("username"); username == "admin" && !op.AdminDefaultPasswordChanged() {
		if err := op.SettingUpsert(model.SettingKeyAdminDefaultPwdChanged, "true"); err != nil {
			// 标记写失败不回滚改密本身: 密码已换新, 只是强制跳转会多留一轮。
			log.Warnf("mark admin password changed failed: %v", err)
		}
	}
	resp.Success(c, "password changed successfully")
}

// changeTimezone 改本人的时区偏好; 空串表示恢复"跟随服务器时区"。
//
// 与 change-username 的关键差别: 改时区**不需要重新登录**, 也**不影响 token**。
// 用户体验上这是设置项的一次就地切换(选完立刻要看到结果), 而改用户名会自增
// token_version 吊销全部会话 —— 那个代价对应的是身份变更, 时区只影响展示口径,
// 不该付同样的代价。所以这里既不 bump token_version, 也不要求客户端重新认证。
//
// 校验统一走 op.UserUpdateTimezone(内核 model.NormalizeTimezone), handler 不做第二套
// 判断: 两处各判一次迟早分叉, 而"哪一处才算准"这种问题会在加新调用方时才暴露。
func changeTimezone(c *gin.Context) {
	var req model.UserChangeTimezone
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	if err := op.UserUpdateTimezone(userID, req.Timezone); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	// 回显归一后的值: 客户端提交 "asia/shanghai" 时存的是 "Asia/Shanghai",
	// 界面显示的必须与库里一致, 否则下一次 checkAuth 会"莫名其妙地变了个写法"。
	resp.Success(c, op.UserTimezoneByID(userID))
}

func changeUsername(c *gin.Context) {
	var user model.UserChangeUsername
	if err := c.ShouldBindJSON(&user); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	userID, _ := middleware.CurrentUser(c)
	if err := op.UserChangeUsername(userID, user.NewUsername); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	resp.Success(c, "username changed successfully")
}

// status 返回当前登录身份, 前端按角色裁剪导航与功能。
func status(c *gin.Context) {
	userID, _ := middleware.CurrentUser(c)
	account, err := op.UserGetByID(userID)
	if err != nil {
		resp.Error(c, http.StatusUnauthorized, resp.ErrUnauthorized)
		return
	}
	view := account.View()
	view.MustChangePassword = account.Role == model.RoleAdmin && !op.AdminDefaultPasswordChanged()
	resp.Success(c, view)
}

func listUsers(c *gin.Context) {
	resp.Success(c, op.UserList())
}

// createUser 管理员建号: 角色与状态均由请求指定。
func createUser(c *gin.Context) {
	var req model.UserManageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	status := req.Status
	if status == "" {
		status = model.StatusActive
	}
	account, err := op.UserCreate(req.Username, req.Email, req.Password, req.Role, status)
	if err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "user.create", fmt.Sprintf("%s#%d", account.Username, account.ID), fmt.Sprintf("role=%s status=%s tier=%s", account.Role, account.Status, account.EffectiveTier()))
	resp.Success(c, account.View())
}

// updateUser 管理员修改账号: 用户名、邮箱、角色、状态、余额、密码按需更新, 留空即不改。
func updateUser(c *gin.Context) {
	var req model.UserManageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	account, err := op.UserGetByID(req.ID)
	if err != nil {
		resp.Error(c, http.StatusNotFound, err.Error())
		return
	}
	target := fmt.Sprintf("%s#%d", account.Username, account.ID)
	if req.Username != "" && req.Username != account.Username {
		old := account.Username
		if err := op.UserChangeUsername(req.ID, req.Username); err != nil {
			resp.Error(c, http.StatusBadRequest, err.Error())
			return
		}
		audit(c, "user.update", target, fmt.Sprintf("username: %s -> %s", old, req.Username))
	}
	if req.Email != "" && req.Email != account.Email {
		old := account.Email
		if err := op.UserUpdateEmail(req.ID, req.Email); err != nil {
			resp.Error(c, http.StatusBadRequest, err.Error())
			return
		}
		audit(c, "user.update", target, fmt.Sprintf("email: %s -> %s", old, req.Email))
	}
	if req.Role != "" && req.Role != account.Role {
		old := account.Role
		if err := op.UserUpdateRole(req.ID, req.Role); err != nil {
			resp.Error(c, http.StatusBadRequest, err.Error())
			return
		}
		audit(c, "user.update", target, fmt.Sprintf("role: %s -> %s", old, req.Role))
	}
	if req.Status != "" && req.Status != account.Status {
		old := account.Status
		if err := op.UserUpdateStatus(req.ID, req.Status); err != nil {
			resp.Error(c, http.StatusBadRequest, err.Error())
			return
		}
		audit(c, "user.update", target, fmt.Sprintf("status: %s -> %s", old, req.Status))
	}
	if req.Tier != "" && req.Tier != account.EffectiveTier() {
		old := account.EffectiveTier()
		if err := op.UserUpdateTier(req.ID, req.Tier); err != nil {
			resp.Error(c, http.StatusBadRequest, err.Error())
			return
		}
		audit(c, "user.tier", target, fmt.Sprintf("tier: %s -> %s", old, req.Tier))
	}
	// 即使目标值等于缓存余额也交由资金层核对数据库, 避免缓存过期时跳过调账。
	if req.Balance != nil {
		old := account.Balance
		actorID, _ := middleware.CurrentUser(c)
		if err := op.UserSetBalance(req.ID, *req.Balance, actorID, "", "管理员调整"); err != nil {
			resp.Error(c, http.StatusBadRequest, err.Error())
			return
		}
		audit(c, "user.balance", target, fmt.Sprintf("balance: %.6f -> %.6f", old, *req.Balance))
	}
	if req.CreditLimit != nil {
		old := account.CreditLimit
		if err := op.UserUpdateCreditLimit(req.ID, *req.CreditLimit); err != nil {
			resp.Error(c, http.StatusBadRequest, err.Error())
			return
		}
		audit(c, "user.credit_limit", target, fmt.Sprintf("credit_limit: %.6f -> %.6f", old, *req.CreditLimit))
	}
	if req.Password != "" {
		if err := op.UserResetPassword(req.ID, req.Password); err != nil {
			resp.Error(c, http.StatusBadRequest, err.Error())
			return
		}
		audit(c, "user.reset-password", target, "")
	}
	account, err = op.UserGetByID(req.ID)
	if err != nil {
		resp.Error(c, http.StatusNotFound, err.Error())
		return
	}
	resp.Success(c, account.View())
}

// resetPassword 管理员重置任意账号密码(渠道商无用户管理, 不存在此能力)。
func resetPassword(c *gin.Context) {
	var req model.UserManageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidJSON)
		return
	}
	if err := op.UserResetPassword(req.ID, req.Password); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	if account, err := op.UserGetByID(req.ID); err == nil {
		audit(c, "user.reset-password", fmt.Sprintf("%s#%d", account.Username, account.ID), "")
	}
	resp.Success(c, "password reset successfully")
}

func deleteUser(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		resp.Error(c, http.StatusBadRequest, resp.ErrInvalidParam)
		return
	}
	currentID, _ := middleware.CurrentUser(c)
	if uint(id) == currentID {
		resp.Error(c, http.StatusBadRequest, "cannot delete yourself")
		return
	}
	target := strconv.Itoa(id)
	if account, err := op.UserGetByID(uint(id)); err == nil {
		target = fmt.Sprintf("%s#%d", account.Username, account.ID)
	}
	if err := op.UserDelete(uint(id)); err != nil {
		resp.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	audit(c, "user.delete", target, "")
	resp.Success(c, nil)
}
