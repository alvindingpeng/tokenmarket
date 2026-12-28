package pluginhost

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/log"
)

//go:embed host.mjs
var hostScriptBytes []byte

var (
	defaultHostOnce sync.Once
	defaultHostInst *Host
)

// Default returns the process-wide shared Host instance.
func Default() *Host {
	defaultHostOnce.Do(func() {
		defaultHostInst = NewHost("")
	})
	return defaultHostInst
}

// CloseDefault terminates the shared Bun plugin host gracefully during shutdown.
func CloseDefault() error {
	if defaultHostInst == nil {
		return nil
	}
	return defaultHostInst.Close()
}

type rpcFrame struct {
	ID         int64             `json:"id"`
	Result     json.RawMessage   `json:"result,omitempty"`
	Error      *rpcErrorPayload  `json:"error,omitempty"`
	Event      string            `json:"event,omitempty"`
	Status     int               `json:"status,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	Data       string            `json:"data,omitempty"`
	Level      string            `json:"level,omitempty"`
	Message    string            `json:"message,omitempty"`
	Provider   string            `json:"provider,omitempty"`
	AccountKey string            `json:"accountKey,omitempty"`
	Auth       map[string]any    `json:"auth,omitempty"`
}

type rpcErrorPayload struct {
	Message string `json:"message"`
}

type rpcPending struct {
	ch chan rpcFrame
}

// Host manages a single persistent Bun/Node subprocess executing Magpie/OpenCode provider plugins.
type Host struct {
	mu             sync.Mutex
	writeMu        sync.Mutex
	baseDir        string
	scriptPath     string
	cmd            *exec.Cmd
	stdin          io.WriteCloser
	waitDone       chan struct{}
	nextID         atomic.Int64
	pending        map[int64]*rpcPending
	streams        map[int64]*streamCall
	specs          []PluginSpec
	providers      map[string]ProviderDescriptor
	loaded         []ReloadPluginStatus
	runtime        RuntimeStatus
	OnAuthUpdated  func(provider, accountKey string, auth map[string]any)
	HTTPClientFunc func() (*http.Client, error)
	lastStderr     string
}

// absIfNonEmpty resolves p to an absolute path. The JS host runs with cmd.Dir = baseDir,
// so any relative script or plugin path would otherwise be resolved twice (baseDir/baseDir/...).
func absIfNonEmpty(p string) string {
	if strings.TrimSpace(p) == "" {
		return ""
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// NewHost creates an isolated plugin Host instance (pass empty baseDir to configure later via SetBaseDir).
func NewHost(baseDir string) *Host {
	return &Host{
		baseDir:   absIfNonEmpty(baseDir),
		pending:   make(map[int64]*rpcPending),
		streams:   make(map[int64]*streamCall),
		providers: make(map[string]ProviderDescriptor),
	}
}

// SetBaseDir configures the host working directory where plugin files and host.mjs are stored.
func (h *Host) SetBaseDir(dir string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.baseDir = absIfNonEmpty(dir)
}

// BaseDir returns the configured plugin storage directory.
func (h *Host) BaseDir() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.baseDir
}

// RuntimeStatus inspects available JS runtime (bun preferred, node fallback) and process liveness.
func (h *Host) RuntimeStatus() RuntimeStatus {
	rt := ResolveRuntime()
	h.mu.Lock()
	rt.Running = h.cmd != nil && h.cmd.Process != nil
	h.mu.Unlock()
	return rt
}

// Providers returns a snapshot of all currently loaded provider descriptors.
func (h *Host) Providers() []ProviderDescriptor {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]ProviderDescriptor, 0, len(h.providers))
	for _, p := range h.providers {
		out = append(out, p)
	}
	return out
}

// ProviderOf returns a loaded provider descriptor by provider ID.
func (h *Host) ProviderOf(providerID string) (ProviderDescriptor, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, ok := h.providers[strings.TrimSpace(providerID)]
	return p, ok
}

// Reload starts the JS plugin host if needed and reloads the specified plugin list.
func (h *Host) Reload(ctx context.Context, specs []PluginSpec) ([]ReloadPluginStatus, []ProviderDescriptor, error) {
	resolvedSpecs := make([]PluginSpec, len(specs))
	for i, spec := range specs {
		resolvedSpecs[i] = spec
		resolvedSpecs[i].Dir = absIfNonEmpty(spec.Dir)
	}
	h.mu.Lock()
	h.specs = resolvedSpecs
	h.mu.Unlock()

	if err := h.ensureStarted(); err != nil {
		return nil, nil, err
	}
	baseDir := h.BaseDir()

	raw, err := h.call(ctx, "reload", map[string]any{
		"baseDir": baseDir,
		"plugins": resolvedSpecs,
	})
	if err != nil {
		return nil, nil, err
	}

	var resp struct {
		Loaded    []ReloadPluginStatus `json:"loaded"`
		Providers []ProviderDescriptor `json:"providers"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, nil, fmt.Errorf("decode reload response: %w", err)
	}

	next := make(map[string]ProviderDescriptor, len(resp.Providers))
	for _, p := range resp.Providers {
		next[p.ID] = p
	}
	h.mu.Lock()
	h.loaded = resp.Loaded
	h.providers = next
	h.mu.Unlock()

	return resp.Loaded, resp.Providers, nil
}

// AuthorizeStart begins a sign-in flow for the given plugin provider method.
func (h *Host) AuthorizeStart(ctx context.Context, provider string, methodIndex int, inputs map[string]any, proxy, accountKey string) (AuthorizeStartResult, error) {
	if err := h.ensureReady(ctx); err != nil {
		return AuthorizeStartResult{}, err
	}
	raw, err := h.call(ctx, "authorize_start", map[string]any{
		"provider":    provider,
		"methodIndex": methodIndex,
		"inputs":      inputs,
		"proxy":       proxy,
		"accountKey":  accountKey,
	})
	if err != nil {
		return AuthorizeStartResult{}, err
	}
	var out AuthorizeStartResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return AuthorizeStartResult{}, err
	}
	return out, nil
}

// AuthorizeComplete finishes an OAuth or device-code sign-in session.
func (h *Host) AuthorizeComplete(ctx context.Context, session, code string) (AuthorizeStartResult, error) {
	if err := h.ensureReady(ctx); err != nil {
		return AuthorizeStartResult{}, err
	}
	raw, err := h.call(ctx, "authorize_complete", map[string]any{
		"session": session,
		"code":    code,
	})
	if err != nil {
		return AuthorizeStartResult{}, err
	}
	var out AuthorizeStartResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return AuthorizeStartResult{}, err
	}
	return out, nil
}

// Models discovers available models for an account via config() + provider.models().
func (h *Host) Models(ctx context.Context, provider, accountKey string, auth map[string]any, proxy string) ([]DiscoveredModel, error) {
	if err := h.ensureReady(ctx); err != nil {
		return nil, err
	}
	raw, err := h.call(ctx, "models", map[string]any{
		"provider":   provider,
		"accountKey": accountKey,
		"auth":       auth,
		"proxy":      proxy,
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		Models []DiscoveredModel `json:"models"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out.Models, nil
}

// Usage queries the plugin's auth.usage hook for subscription allowance windows and wallet balance.
func (h *Host) Usage(ctx context.Context, provider, accountKey string, auth map[string]any, proxy string) (UsageResult, error) {
	if err := h.ensureReady(ctx); err != nil {
		return UsageResult{}, err
	}
	raw, err := h.call(ctx, "usage", map[string]any{
		"provider":   provider,
		"accountKey": accountKey,
		"auth":       auth,
		"proxy":      proxy,
	})
	if err != nil {
		return UsageResult{}, err
	}
	var out UsageResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return UsageResult{}, err
	}
	return out, nil
}

// Checkin triggers auth.checkin for an account.
func (h *Host) Checkin(ctx context.Context, provider, accountKey string, auth map[string]any, proxy string) (CheckinResult, error) {
	if err := h.ensureReady(ctx); err != nil {
		return CheckinResult{}, err
	}
	raw, err := h.call(ctx, "checkin", map[string]any{
		"provider":   provider,
		"accountKey": accountKey,
		"auth":       auth,
		"proxy":      proxy,
	})
	if err != nil {
		return CheckinResult{}, err
	}
	var out CheckinResult
	if err := json.Unmarshal(raw, &out); err != nil {
		return CheckinResult{}, err
	}
	return out, nil
}

// PrepareRequest resolves auth headers, baseURL, and custom fetch flag via auth.loader & chat.headers.
func (h *Host) PrepareRequest(ctx context.Context, provider, accountKey string, auth map[string]any, proxy, modelName, npm string, headers map[string]string) (PreparedRequest, error) {
	if err := h.ensureReady(ctx); err != nil {
		return PreparedRequest{}, err
	}
	raw, err := h.call(ctx, "prepare_request", map[string]any{
		"provider":   provider,
		"accountKey": accountKey,
		"auth":       auth,
		"proxy":      proxy,
		"model":      modelName,
		"npm":        npm,
		"headers":    headers,
	})
	if err != nil {
		return PreparedRequest{}, err
	}
	var out PreparedRequest
	if err := json.Unmarshal(raw, &out); err != nil {
		return PreparedRequest{}, err
	}
	return out, nil
}

// Close shuts down the running JS host subprocess cleanly without calling cmd.Wait()
// concurrently with readStdoutLoop (which owns reaping the child process).
func (h *Host) Close() error {
	h.mu.Lock()
	cmd := h.cmd
	stdin := h.stdin
	waitDone := h.waitDone
	h.cmd = nil
	h.stdin = nil
	h.waitDone = nil
	h.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	if cmd != nil && cmd.Process != nil {
		if waitDone != nil {
			select {
			case <-waitDone:
				return nil
			case <-time.After(2 * time.Second):
				_ = cmd.Process.Kill()
				select {
				case <-waitDone:
				case <-time.After(1 * time.Second):
				}
			}
		} else {
			_ = cmd.Process.Kill()
		}
	}
	return nil
}

// ResolveRuntime locates bun (preferred) or node on this machine.
func ResolveRuntime() RuntimeStatus {
	candidates := make([]string, 0, 6)
	if envBin := strings.TrimSpace(os.Getenv("SWITCHYARD_BUN_BIN")); envBin != "" {
		candidates = append(candidates, envBin)
	}
	home, _ := os.UserHomeDir()
	for _, p := range []string{
		"/opt/switchyard/bin/bun",
		"/usr/local/bin/bun",
		"/opt/homebrew/bin/bun",
		filepath.Join(home, ".bun/bin/bun"),
	} {
		candidates = append(candidates, p)
	}
	if found, err := exec.LookPath("bun"); err == nil {
		candidates = append(candidates, found)
	}
	for _, path := range candidates {
		if path == "" {
			continue
		}
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			out, _ := exec.Command(path, "--version").CombinedOutput()
			return RuntimeStatus{
				Available: true,
				Runtime:   "bun",
				Version:   strings.TrimSpace(string(out)),
				Path:      path,
			}
		}
	}
	if nodePath, err := exec.LookPath("node"); err == nil {
		out, _ := exec.Command(nodePath, "--version").CombinedOutput()
		return RuntimeStatus{
			Available: true,
			Runtime:   "node",
			Version:   strings.TrimSpace(string(out)),
			Path:      nodePath,
		}
	}
	return RuntimeStatus{Available: false}
}

func (h *Host) ensureReady(ctx context.Context) error {
	h.mu.Lock()
	running := h.cmd != nil && h.cmd.Process != nil
	specs := append([]PluginSpec(nil), h.specs...)
	h.mu.Unlock()

	if running {
		return nil
	}
	if err := h.ensureStarted(); err != nil {
		return err
	}
	if len(specs) > 0 {
		_, _, err := h.Reload(ctx, specs)
		return err
	}
	return nil
}

func (h *Host) ensureStarted() error {
	h.mu.Lock()
	if h.cmd != nil && h.cmd.Process != nil {
		h.mu.Unlock()
		return nil
	}
	rt := ResolveRuntime()
	if !rt.Available {
		h.mu.Unlock()
		return fmt.Errorf("no JS runtime found (install bun to /usr/local/bin/bun)")
	}
	baseDir := h.baseDir
	if baseDir == "" {
		baseDir = filepath.Join(os.TempDir(), "switchyard-pluginhost")
	}
	baseDir = absIfNonEmpty(baseDir)
	h.baseDir = baseDir
	h.lastStderr = ""
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		h.mu.Unlock()
		return err
	}
	scriptPath := filepath.Join(baseDir, "host.mjs")
	if err := os.WriteFile(scriptPath, hostScriptBytes, 0o644); err != nil {
		h.mu.Unlock()
		return fmt.Errorf("write host.mjs: %w", err)
	}

	args := []string{scriptPath}
	if rt.Runtime == "bun" {
		args = []string{"run", scriptPath}
	}
	cmd := exec.Command(rt.Path, args...)
	cmd.Dir = baseDir
	cmd.Env = append(os.Environ(), "NODE_NO_WARNINGS=1")

	stdin, err := cmd.StdinPipe()
	if err != nil {
		h.mu.Unlock()
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		h.mu.Unlock()
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		h.mu.Unlock()
		return err
	}
	if err := cmd.Start(); err != nil {
		h.mu.Unlock()
		return fmt.Errorf("start %s plugin host: %w", rt.Runtime, err)
	}

	waitDone := make(chan struct{})
	h.cmd = cmd
	h.stdin = stdin
	h.waitDone = waitDone
	h.scriptPath = scriptPath
	h.runtime = rt
	h.mu.Unlock()

	go h.readStdoutLoop(cmd, stdout, waitDone)
	go h.readStderrLoop(stderr)
	return nil
}

func (h *Host) writeRPC(payload any) error {
	line, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	line = append(line, '\n')

	h.writeMu.Lock()
	defer h.writeMu.Unlock()

	h.mu.Lock()
	stdin := h.stdin
	h.mu.Unlock()
	if stdin == nil {
		return errors.New("plugin host stdin closed")
	}
	_, err = stdin.Write(line)
	return err
}

func (h *Host) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := h.nextID.Add(1)
	waiter := &rpcPending{ch: make(chan rpcFrame, 1)}

	h.mu.Lock()
	h.pending[id] = waiter
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.pending, id)
		h.mu.Unlock()
	}()

	if err := h.writeRPC(map[string]any{
		"id":     id,
		"method": method,
		"params": params,
	}); err != nil {
		return nil, err
	}

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case frame, ok := <-waiter.ch:
		if !ok {
			h.mu.Lock()
			lastErr := h.lastStderr
			h.mu.Unlock()
			if lastErr != "" {
				return nil, fmt.Errorf("plugin host terminated during RPC call: %s", lastErr)
			}
			return nil, errors.New("plugin host terminated during RPC call")
		}
		if frame.Error != nil {
			return nil, errors.New(frame.Error.Message)
		}
		return frame.Result, nil
	}
}

func (h *Host) readStderrLoop(r io.Reader) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line != "" {
			h.mu.Lock()
			h.lastStderr = line
			h.mu.Unlock()
			log.Warnf("pluginhost stderr: %s", line)
		}
	}
}

func (h *Host) readStdoutLoop(cmd *exec.Cmd, r io.Reader, waitDone chan struct{}) {
	defer close(waitDone)
	reader := bufio.NewReaderSize(r, 256<<10)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			var frame rpcFrame
			if uErr := json.Unmarshal(line, &frame); uErr == nil {
				h.dispatchFrame(frame)
			}
		}
		if err != nil {
			break
		}
	}

	_ = cmd.Wait()
	h.failAllInflight(cmd, errors.New("plugin host exited"))
}

func (h *Host) dispatchFrame(frame rpcFrame) {
	if frame.ID == 0 {
		switch frame.Event {
		case "log":
			if frame.Message != "" {
				log.Infof("plugin[%s]: %s", frame.Level, frame.Message)
			}
		case "auth_updated":
			if cb := h.OnAuthUpdated; cb != nil && frame.AccountKey != "" && frame.Auth != nil {
				copied := make(map[string]any, len(frame.Auth))
				for k, v := range frame.Auth {
					copied[k] = v
				}
				go cb(frame.Provider, frame.AccountKey, copied)
			}
		}
		return
	}

	h.mu.Lock()
	stream := h.streams[frame.ID]
	waiter := h.pending[frame.ID]
	h.mu.Unlock()

	if stream != nil {
		stream.handleFrame(frame, func(rawB64 string) ([]byte, error) {
			return base64.StdEncoding.DecodeString(rawB64)
		})
		return
	}

	if waiter != nil {
		select {
		case waiter.ch <- frame:
		default:
		}
	}
}

func (h *Host) failAllInflight(exitedCmd *exec.Cmd, reason error) {
	h.mu.Lock()
	if h.cmd == exitedCmd {
		h.cmd = nil
		h.stdin = nil
		h.waitDone = nil
	}
	pending := h.pending
	streams := h.streams
	h.pending = make(map[int64]*rpcPending)
	h.streams = make(map[int64]*streamCall)
	h.mu.Unlock()

	for _, w := range pending {
		close(w.ch)
	}
	for _, s := range streams {
		s.fail(reason)
	}
}
