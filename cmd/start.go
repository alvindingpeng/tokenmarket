package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/alvindingpeng/switchyard/internal/alert"
	"github.com/alvindingpeng/switchyard/internal/cluster"
	"github.com/alvindingpeng/switchyard/internal/conf"
	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/alvindingpeng/switchyard/internal/pluginhost"
	"github.com/alvindingpeng/switchyard/internal/relay"
	"github.com/alvindingpeng/switchyard/internal/rhttp"
	"github.com/alvindingpeng/switchyard/internal/server"
	"github.com/alvindingpeng/switchyard/internal/server/auth"
	"github.com/alvindingpeng/switchyard/internal/subplatform"
	"github.com/alvindingpeng/switchyard/internal/task"
	"github.com/alvindingpeng/switchyard/internal/update"
	"github.com/alvindingpeng/switchyard/internal/utils/shutdown"
	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

var cfgFile string

// 演练开关: --database / --port 让同一份 config 指向副本库/隔离端口(部署前演练),
// 不必临时改生产 config。不给时行为不变(config 的 database.path / server.port)。
var startDBOverride string
var startPortOverride int

var startCmd = &cobra.Command{
	Use:   "start",
	Short: "Start " + conf.APP_NAME,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		conf.PrintBanner()
		if err := conf.Load(cfgFile); err != nil {
			return err
		}
		if level, err := log.ParseLevel(conf.AppConfig.Log.Level); err == nil {
			log.SetLevel(level)
		}
		return nil
	},
	Run: func(cmd *cobra.Command, args []string) {
		shutdown.Init(log.Default())

		if strings.TrimSpace(startDBOverride) != "" {
			conf.AppConfig.Database.Path = strings.TrimSpace(startDBOverride)
		}
		if startPortOverride != 0 {
			conf.AppConfig.Server.Port = startPortOverride
		}

		// 静态凭据信封加密: 主密钥来自外部文件/环境变量(secret.go), 缺失或非法一律拒绝启动(fail closed),
		// 没有"未配置主密钥就明文跑"的降级模式。必须先于任何写库就绪, 保证从第一行起就是密文落库。
		// 这两类失败以非零码退出: systemd 要能看见失败(Restart=on-failure 才有机会在补配密钥后拉起),
		// 悄悄 exit 0 会把"没起来"伪装成"正常结束"。
		if err := initSecretStore(); err != nil {
			log.Errorf("secret master key init error: %v", err)
			os.Exit(1)
		}
		dbStarted := time.Now()
		if err := db.InitDB(conf.AppConfig.Database.Type, conf.AppConfig.Database.Path, conf.IsDebug()); err != nil {
			log.Errorf("database init error: %v", err)
			os.Exit(1)
		}
		log.Infof("database init complete in %s", time.Since(dbStarted).Round(time.Millisecond))
		shutdown.Register("db.Close", db.Close)

		cluster.Init(context.Background())
		shutdown.Register("cluster.Close", cluster.Close)
		task.LeaderGuard = cluster.IsLeader

		// 既有明文原子幂等迁移: 存量明文凭据就地包进信封(重复启动零写入);
		// 存量信封打不开(主密钥配错/keyID 不符)在这里 fail closed, 不带错误密钥继续跑。
		secretStarted := time.Now()
		if stats, err := db.MigrateSecretRows(context.Background(), false); err != nil {
			log.Errorf("secret migration error: %v", err)
			os.Exit(1)
		} else {
			// 每次启动都打一行全量验证结果: 库里每个信封都已用当前主密钥逐条验开,
			// 错误 KEK 在这里就 fail closed(上一行 exit 1), 不必等有流量才发现;
			// 这行日志就是"启动时已验证所有加密行"的可见凭证。
			log.Infof("secret at-rest verified in %s: encrypted_rows=%d newly_encrypted=%d (settings=%d channel_keys=%d egresses=%d) empty_skipped=%d",
				time.Since(secretStarted).Round(time.Millisecond),
				stats.AlreadyEncrypted, stats.Total(), stats.SettingsEncrypted, stats.ChannelKeysEncrypted, stats.EgressesEncrypted, stats.EmptySkipped)
		}

		if err := op.InitCache(); err != nil {
			log.Errorf("cache init error: %v", err)
			os.Exit(1)
		}
		if err := op.InitPluginHost(context.Background(), filepath.Dir(conf.AppConfig.Database.Path), rhttp.Proxy); err != nil {
			log.Warnf("plugin host init warning: %v", err)
		}
		shutdown.Register("pluginhost.Close", pluginhost.CloseDefault)

		// 订阅平台描述自洽校验。加平台时最容易漏的是"方言可用"与"账号平台已登记",
		// 两者编译期都不报错, 只会在用户建完渠道点登录之后才失败 —— 在启动时挡下来。
		if problems := subplatform.Validate(); len(problems) > 0 {
			for _, p := range problems {
				log.Error(p)
			}
			log.Errorf("subscription platform descriptions invalid: %d problem(s)", len(problems))
			os.Exit(1)
		}
		shutdown.Register("op.SaveCache", op.SaveCache)

		// 告警外发接线: op 负责站内告警落库, alert 负责按 alert_channels 分发到 webhook/telegram/email。
		// alert 读设置要 op、op 发告警要 alert, 直接互相 import 会成环, 故两个方向都在这里注入。
		// 必须在 InitCache 之后: 设置读取依赖设置缓存。
		alert.SettingsProvider = op.SettingGetString
		op.AlertDispatcher = func(ctx context.Context, a alert.Alert) bool {
			return alert.Send(ctx, a)
		}
		// 细致版本额外带回失败原因: 补发任务要靠它判断"为什么没送到"并展示给管理员。
		// 两个都注入, 老路径不受影响。
		op.AlertDispatcherDetailed = alert.SendDetailed

		// 后台自动添加的探测客户端工厂: 后台任务要按渠道配置建 HTTP 客户端, 而建客户端要读设置
		// (rhttp 依赖 op), op 反向 import rhttp 会成环, 故在这里注入。
		// 与保存触发的自动添加共用 rhttp.ForChannel, 两处出口选择不会漂移。
		op.ProbeClientFactory = rhttp.ForChannel
		op.ProbeBreakerTarget = relay.ProbeBreakerTarget

		// 后台任务故障接线: 任务连续失败达到阈值后经同一条告警管道通知管理员。
		// 改造前任务失败只有 log.Warnf —— 备份不再产出、归档停在原地都没人知道,
		// 直到日志把磁盘写满才暴露。
		task.OnTaskFailure = func(name string, consecutive int, reason string) {
			op.RaiseTaskFailureAlert(name, consecutive, reason)
		}
		task.OnTaskRecovered = func(name string, consecutive int) {
			op.RaiseTaskRecoveredAlert(name, consecutive)
		}

		if err := op.UserInit(); err != nil {
			log.Errorf("user init error: %v", err)
			return
		}

		// 渠道准入审核存量回填(P1): 上线前已发布的渠道直接置 approved 并写指纹基线。
		// 幂等条件 shared=1 且 review_status=draft 只命中历史行, 重复启动零副作用; 回填写一条汇总审计。
		if backfilled, err := op.ChannelReviewBackfill(context.Background()); err != nil {
			log.Errorf("channel review backfill error: %v", err)
			return
		} else if backfilled > 0 {
			log.Infof("channel review backfill: %d legacy shared channels approved", backfilled)
		}

		// 发布编码规则切换(v0.32.0): 存量 10 位随机码一次性换成 4 位顺序号(1001 起, 展示 #1001)。
		// 幂等: 已是数字编码一律不重排, 重复启动零改动; 切换写一条汇总审计。
		if recoded, err := op.ShareCodeBackfill(context.Background()); err != nil {
			log.Errorf("share code backfill error: %v", err)
			return
		} else if recoded > 0 {
			log.Infof("share code backfill: %d channels recoded to 4-digit codes", recoded)
		}

		// 限流策略缓存与路由状态恢复: 必须在服务就绪前完成, 保证重启后限流口径与选路状态连续。
		if err := op.RatePolicyInit(); err != nil {
			log.Errorf("rate policy init error: %v", err)
			return
		}
		if err := relay.RestorePersist(); err != nil {
			log.Errorf("relay persist restore error: %v", err)
			return
		}
		// 关闭钩子按注册逆序执行, 此处注册保证落库先于 db.Close。
		shutdown.Register("relay.FlushRoutePersist", func() error {
			relay.FlushRoutePersist()
			return nil
		})

		// 注册在 server.Close 之前, 因逆序执行会位于 HTTP 排空之后、持久化和 db.Close 之前。
		shutdown.Register("task.StopAndWait+op.AlertDispatchDrain", func() error {
			drained := task.StopAndWait(30 * time.Second)
			op.AlertDispatchDrain()
			if !drained {
				return fmt.Errorf("background tasks did not drain within 30 seconds (in_flight=%d)", task.InFlight())
			}
			return nil
		})

		// JWT 全局密钥: 首次启动生成并持久化, 必须在 settings 缓存就绪后初始化.
		if err := auth.InitSecret(); err != nil {
			log.Errorf("auth secret init error: %v", err)
			return
		}

		if err := server.Start(); err != nil {
			log.Errorf("server start error: %v", err)
			return
		}
		shutdown.Register("server.Close", server.Close)

		task.Init()
		go task.RUN()
		go update.HealthCheckAndRollback()
		shutdown.Listen()
	},
}

func init() {
	startCmd.PersistentFlags().StringVar(&cfgFile, "config", "", "config file (default is ./data/config.json)")
	startCmd.PersistentFlags().StringVar(&startDBOverride, "database", "", "override config database.path (e.g. rehearsal against a copied DB)")
	startCmd.PersistentFlags().IntVar(&startPortOverride, "port", 0, "override config server.port (e.g. rehearsal on an isolated port)")
	rootCmd.AddCommand(startCmd)
}
