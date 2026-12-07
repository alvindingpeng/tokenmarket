package relay

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/alvindingpeng/switchyard/internal/op"
	"github.com/looplj/axonhub/llm"
)

// TestSubscriptionChannelRotatesAccounts 是 S4 死代码修复的验收测试。
//
// 它不看 SelectChannelKey 的返回值(那个函数本来就对), 而是看转发真正发出去的凭据:
// 同一订阅渠道挂两个账号, 连续转发两次, 上游必须收到两把不同的 Bearer。
//
// 为什么必须端到端: S4 修的是 handler 里的分支判断。若只测 SelectChannelKey,
// 把 handler 改回死代码状态测试依然全绿 —— 那证明不了修复生效。
func TestSubscriptionChannelRotatesAccounts(t *testing.T) {
	var mu sync.Mutex
	received := []string{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		received = append(received, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	defer upstream.Close()

	// 两个订阅账号, 优先级逐个递增; 授权只会绑第一个(见 grantKeyName)。
	keySpecs := []model.ChannelKeyConfig{
		{Name: "account-1", Key: "token-one", Enabled: true, Priority: 1},
		{Name: "account-2", Key: "token-two", Enabled: true, Priority: 2},
	}
	env := newRelayGroupDialect(t, upstream.URL, model.ProtocolOpenAIChatCompletion, model.MediaKindText, 1,
		model.DefaultGroupRelayConfigForMode(model.GroupModeFailover), model.DialectSubscription, keySpecs)

	body := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}]}`, env.group)
	for i := 0; i < 2; i++ {
		w := forwardRequest(llm.APIFormatOpenAIChatCompletion, env.userID, body)
		if w.Code != http.StatusOK {
			t.Fatalf("第 %d 次转发失败: code=%d body=%s", i, w.Code, w.Body.String())
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 2 {
		t.Fatalf("上游应收到 2 次请求, 实际 %d 次: %v", len(received), received)
	}
	// 核心断言: 两次用的必须是不同账号。死代码状态下这里会是同一个。
	if received[0] == received[1] {
		t.Fatalf("订阅渠道多账号未轮换, 两次都用 %q —— SelectChannelKey 仍是死代码", received[0])
	}
	for i, auth := range received {
		if !strings.Contains(auth, "token-one") && !strings.Contains(auth, "token-two") {
			t.Errorf("第 %d 次用的凭据不属于该渠道: %q", i, auth)
		}
	}
}

// TestGenericChannelKeepsGrantBoundKey 锁定向后兼容: 非订阅渠道仍然只用授权绑定的那把。
//
// 这是 S4 的边界条件。修法 A 的关键承诺是"现有 25 个渠道行为零变化",
// 若这条也轮换起来, 说明改动漏进了普通渠道, 那些渠道的既有多账号隔离会被打乱。
func TestGenericChannelKeepsGrantBoundKey(t *testing.T) {
	var mu sync.Mutex
	received := []string{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		received = append(received, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	defer upstream.Close()

	// 同样是两个账号, 但方言是 generic: 必须始终用授权绑定的 account-1。
	keySpecs := []model.ChannelKeyConfig{
		{Name: "account-1", Key: "token-one", Enabled: true, Priority: 1},
		{Name: "account-2", Key: "token-two", Enabled: true, Priority: 2},
	}
	env := newRelayGroupDialect(t, upstream.URL, model.ProtocolOpenAIChatCompletion, model.MediaKindText, 1,
		model.DefaultGroupRelayConfigForMode(model.GroupModeFailover), model.DialectGeneric, keySpecs)

	body := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi"}]}`, env.group)
	for i := 0; i < 2; i++ {
		w := forwardRequest(llm.APIFormatOpenAIChatCompletion, env.userID, body)
		if w.Code != http.StatusOK {
			t.Fatalf("第 %d 次转发失败: code=%d body=%s", i, w.Code, w.Body.String())
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 2 {
		t.Fatalf("上游应收到 2 次请求, 实际 %d 次", len(received))
	}
	if received[0] != received[1] {
		t.Fatalf("普通渠道不应轮换凭据, 但两次分别是 %q 与 %q", received[0], received[1])
	}
	if !strings.Contains(received[0], "token-one") {
		t.Fatalf("普通渠道应使用授权绑定的 account-1, 实际 %q", received[0])
	}
}

func TestSubscriptionSwitchesKeyWithinRequest(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusTooManyRequests, http.StatusPaymentRequired} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var primaryCalls, secondaryCalls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Header.Get("Authorization") == "Bearer primary" {
					primaryCalls.Add(1)
					w.WriteHeader(status)
					fmt.Fprint(w, `{"error":{"message":"upstream rejected request"}}`)
					return
				}
				if r.Header.Get("Authorization") != "Bearer secondary" {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				secondaryCalls.Add(1)
				fmt.Fprint(w, `{"id":"ok","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
			}))
			defer upstream.Close()
			config := model.DefaultGroupRelayConfigForMode(model.GroupModeScore)
			config.MaxTotalAttempts = 2
			env := newRelayGroupDialect(t, upstream.URL, model.ProtocolOpenAIChatCompletion, model.MediaKindText, 1, config,
				model.DialectSubscription, []model.ChannelKeyConfig{
					{Name: "primary", Key: "primary", Enabled: true, Priority: 1},
					{Name: "secondary", Key: "secondary", Enabled: true, Priority: 2},
				})
			setScoreTestGroup(t, env, config)
			for index := 0; index < 2; index++ {
				body := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi %d"}]}`, env.group, index)
				response := forwardRequest(llm.APIFormatOpenAIChatCompletion, env.userID, body)
				if response.Code != http.StatusOK {
					t.Fatalf("request %d returned %d: %s", index, response.Code, response.Body.String())
				}
			}
			if primaryCalls.Load() != 1 || secondaryCalls.Load() != 2 {
				t.Fatalf("dispatch counts: primary=%d secondary=%d", primaryCalls.Load(), secondaryCalls.Load())
			}
		})
	}
}

func TestGenericGrantPoolSkipsKeysWithoutMatchingGrant(t *testing.T) {
	var primaryCalls, secondaryCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Header.Get("Authorization") {
		case "Bearer primary":
			primaryCalls.Add(1)
			w.WriteHeader(http.StatusPaymentRequired)
			fmt.Fprint(w, `{"error":{"message":"insufficient_balance"}}`)
		case "Bearer secondary":
			secondaryCalls.Add(1)
			fmt.Fprint(w, `{"id":"ok","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
		default:
			t.Error("dispatched using a key without a matching grant")
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer upstream.Close()
	config := model.DefaultGroupRelayConfigForMode(model.GroupModeScore)
	config.MaxTotalAttempts = 2
	env := newRelayGroupDialect(t, upstream.URL, model.ProtocolOpenAIChatCompletion, model.MediaKindText, 1, config,
		model.DialectGeneric, []model.ChannelKeyConfig{
			{Name: "primary", Key: "primary", Enabled: true, Priority: 1},
			{Name: "ungranted", Key: "ungranted", Enabled: true, Priority: 2},
			{Name: "secondary", Key: "secondary", Enabled: true, Priority: 3},
		})
	group := setScoreTestGroup(t, env, config)
	item := group.Items[0]
	scope := model.Scope{ID: env.userID, Role: model.RoleAdmin}
	detail, err := op.ChannelDetailGet(item.ChannelID, scope)
	if err != nil {
		t.Fatal(err)
	}
	detail.KeyRotationStrategy = model.KeyRotationGrantPool
	detail.Grants = append(detail.Grants, model.ChannelGrantConfig{
		ModelName: item.ModelName, KeyName: "secondary", Protocols: model.ProtocolOpenAIChatCompletion,
	})
	if _, err := op.ChannelUpdate(&detail, scope, context.Background()); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 3; index++ {
		body := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi %d"}]}`, env.group, index)
		response := forwardRequest(llm.APIFormatOpenAIChatCompletion, env.userID, body)
		if response.Code != http.StatusOK {
			t.Fatalf("request %d returned %d: %s", index, response.Code, response.Body.String())
		}
	}
	if primaryCalls.Load() != 1 || secondaryCalls.Load() != 3 || op.ChannelQuotaPaused(item.ChannelID) {
		t.Fatalf("wrong failover: primary=%d secondary=%d channel paused=%v",
			primaryCalls.Load(), secondaryCalls.Load(), op.ChannelQuotaPaused(item.ChannelID))
	}
}

func TestGenericChannelRotatesGrantedKeysByDefault(t *testing.T) {
	var mu sync.Mutex
	seenCreds := []string{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cred := r.Header.Get("Authorization")
		if cred == "" {
			cred = r.Header.Get("X-Api-Key")
		}
		mu.Lock()
		seenCreds = append(seenCreds, cred)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "messages") {
			fmt.Fprint(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
			return
		}
		fmt.Fprint(w, `{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	defer upstream.Close()

	keySpecs := []model.ChannelKeyConfig{
		{Name: "account-1", Key: "token-one", Enabled: true, Priority: 1},
		{Name: "account-2", Key: "token-two", Enabled: true, Priority: 2},
	}
	env := newRelayGroupDialect(t, upstream.URL, model.ProtocolOpenAIChatCompletion|model.ProtocolAnthropicMessage, model.MediaKindText, 1,
		model.DefaultGroupRelayConfigForMode(model.GroupModeFailover), model.DialectGeneric, keySpecs)

	scope := model.Scope{ID: env.userID, Role: model.RoleAdmin}
	group, err := op.GroupGetByName(env.group, env.userID)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := op.ChannelDetailGet(group.Items[0].ChannelID, scope)
	if err != nil {
		t.Fatal(err)
	}
	// Default KeyRotationStrategy is roundrobin; grant both keys to the same model.
	detail.Grants = append(detail.Grants, model.ChannelGrantConfig{
		ModelName: group.Items[0].ModelName,
		KeyName:   "account-2",
		Protocols: model.ProtocolOpenAIChatCompletion | model.ProtocolAnthropicMessage,
	})
	if _, err := op.ChannelUpdate(&detail, scope, context.Background()); err != nil {
		t.Fatal(err)
	}

	// OpenAI chat requests with tools must also rotate keys automatically.
	toolBody := fmt.Sprintf(`{"model":%q,"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}],"messages":[{"role":"user","content":"hi"}]}`, env.group)
	for i := 0; i < 2; i++ {
		w := forwardRequest(llm.APIFormatOpenAIChatCompletion, env.userID, toolBody)
		if w.Code != http.StatusOK {
			t.Fatalf("chat tool call %d failed: code=%d body=%s", i, w.Code, w.Body.String())
		}
	}
	// Anthropic messages tool requests must also rotate keys.
	anthropicBody := fmt.Sprintf(`{"model":%q,"max_tokens":16,"tools":[{"name":"lookup","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"hi"}]}`, env.group)
	for i := 0; i < 2; i++ {
		w := forwardRequest(llm.APIFormatAnthropicMessage, env.userID, anthropicBody)
		if w.Code != http.StatusOK {
			t.Fatalf("anthropic tool call %d failed: code=%d body=%s", i, w.Code, w.Body.String())
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seenCreds) != 4 {
		t.Fatalf("want 4 upstream calls, got %d: %v", len(seenCreds), seenCreds)
	}
	if seenCreds[0] == seenCreds[1] {
		t.Fatalf("expected OpenAI tool calls to rotate keys, got same cred twice: %v", seenCreds[:2])
	}
	if seenCreds[2] == seenCreds[3] {
		t.Fatalf("expected Anthropic tool calls to rotate keys, got same cred twice: %v", seenCreds[2:])
	}
}

func TestGenericChannelFailoverAndKeyIsolation(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusTooManyRequests} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var primaryCalls, secondaryCalls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Header.Get("Authorization") == "Bearer primary" {
					primaryCalls.Add(1)
					w.WriteHeader(status)
					fmt.Fprint(w, `{"error":{"message":"key issue"}}`)
					return
				}
				secondaryCalls.Add(1)
				fmt.Fprint(w, `{"id":"ok","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
			}))
			defer upstream.Close()

			config := model.DefaultGroupRelayConfigForMode(model.GroupModeFailover)
			env := newRelayGroupDialect(t, upstream.URL, model.ProtocolOpenAIChatCompletion, model.MediaKindText, 1, config,
				model.DialectGeneric, []model.ChannelKeyConfig{
					{Name: "primary", Key: "primary", Enabled: true, Priority: 1},
					{Name: "secondary", Key: "secondary", Enabled: true, Priority: 2},
				})
			scope := model.Scope{ID: env.userID, Role: model.RoleAdmin}
			group, _ := op.GroupGetByName(env.group, env.userID)
			channelID := group.Items[0].ChannelID
			detail, err := op.ChannelDetailGet(channelID, scope)
			if err != nil {
				t.Fatal(err)
			}
			detail.KeyRotationStrategy = "failover"
			detail.Grants = append(detail.Grants, model.ChannelGrantConfig{
				ModelName: group.Items[0].ModelName, KeyName: "secondary", Protocols: model.ProtocolOpenAIChatCompletion,
			})
			if _, err := op.ChannelUpdate(&detail, scope, context.Background()); err != nil {
				t.Fatal(err)
			}

			for i := 0; i < 2; i++ {
				w := forwardRequest(llm.APIFormatOpenAIChatCompletion, env.userID, fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi %d"}]}`, env.group, i))
				if w.Code != http.StatusOK {
					t.Fatalf("request %d failed: status=%d body=%s", i, w.Code, w.Body.String())
				}
			}
			if primaryCalls.Load() != 1 || secondaryCalls.Load() != 2 {
				t.Fatalf("expected failover calls primary=1 secondary=2, got primary=%d secondary=%d", primaryCalls.Load(), secondaryCalls.Load())
			}
			if op.ChannelQuotaPaused(channelID) {
				t.Fatal("channel should not be quota-paused while secondary key remains healthy")
			}
		})
	}
}

func TestGenericChannelPartialProtocolKeyRotation(t *testing.T) {
	var mu sync.Mutex
	var chatAuths []string
	var responseAuths []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if strings.HasSuffix(r.URL.Path, "/responses") {
			responseAuths = append(responseAuths, r.Header.Get("Authorization"))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"id":"resp_1","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1}}`)
			return
		}
		chatAuths = append(chatAuths, r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"ok","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
	}))
	defer upstream.Close()

	env := newRelayGroupDialect(t, upstream.URL, model.ProtocolOpenAIChatCompletion|model.ProtocolOpenAIResponse, model.MediaKindText, 1,
		model.DefaultGroupRelayConfigForMode(model.GroupModeFailover), model.DialectGeneric, []model.ChannelKeyConfig{
			{Name: "k1", Key: "key-both", Enabled: true, Priority: 1},
			{Name: "k2", Key: "key-chat-only", Enabled: true, Priority: 2},
		})
	scope := model.Scope{ID: env.userID, Role: model.RoleAdmin}
	group, _ := op.GroupGetByName(env.group, env.userID)
	detail, err := op.ChannelDetailGet(group.Items[0].ChannelID, scope)
	if err != nil {
		t.Fatal(err)
	}
	// k2 only supports ChatCompletion, while k1 supports ChatCompletion|Response.
	detail.Grants = append(detail.Grants, model.ChannelGrantConfig{
		ModelName: group.Items[0].ModelName, KeyName: "k2", Protocols: model.ProtocolOpenAIChatCompletion,
	})
	if _, err := op.ChannelUpdate(&detail, scope, context.Background()); err != nil {
		t.Fatal(err)
	}

	// Chat requests should rotate across both k1 and k2.
	for i := 0; i < 2; i++ {
		w := forwardRequest(llm.APIFormatOpenAIChatCompletion, env.userID, fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi %d"}]}`, env.group, i))
		if w.Code != http.StatusOK {
			t.Fatalf("chat %d failed: %d %s", i, w.Code, w.Body.String())
		}
	}
	// Response requests should use k1 (exact passthrough protocol).
	for i := 0; i < 2; i++ {
		w := forwardRequest(llm.APIFormatOpenAIResponse, env.userID, fmt.Sprintf(`{"model":%q,"input":"hi %d"}`, env.group, i))
		if w.Code != http.StatusOK {
			t.Fatalf("response %d failed: %d %s", i, w.Code, w.Body.String())
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(chatAuths) != 2 || chatAuths[0] == chatAuths[1] {
		t.Fatalf("expected chat requests to rotate k1/k2, got %v", chatAuths)
	}
	if len(responseAuths) != 2 || responseAuths[0] != "Bearer key-both" || responseAuths[1] != "Bearer key-both" {
		t.Fatalf("expected responses requests to route strictly to k1, got %v", responseAuths)
	}
}
