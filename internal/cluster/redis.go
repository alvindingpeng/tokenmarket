package cluster

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrRedisNil is returned when a Redis key does not exist.
var ErrRedisNil = errors.New("redis: nil")

// RedisClient is a minimal, zero-dependency RESP2 TCP client supporting the
// commands needed for HA leader election, response caching, and rate hints.
type RedisClient struct {
	addr     string
	password string
	db       int
	prefix   string
	timeout  time.Duration

	mu   sync.Mutex
	conn net.Conn
	r    *bufio.Reader
}

// NewRedisClient creates a client if addr is non-empty; otherwise returns nil.
func NewRedisClient(addr, password string, db int, prefix string) *RedisClient {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return nil
	}
	if prefix == "" {
		prefix = "switchyard:"
	}
	return &RedisClient{
		addr:     addr,
		password: password,
		db:       db,
		prefix:   prefix,
		timeout:  3 * time.Second,
	}
}

func (c *RedisClient) Key(k string) string {
	return c.prefix + k
}

func (c *RedisClient) ensureConnLocked(ctx context.Context) error {
	if c.conn != nil {
		return nil
	}
	d := net.Dialer{Timeout: c.timeout}
	conn, err := d.DialContext(ctx, "tcp", c.addr)
	if err != nil {
		return err
	}
	c.conn = conn
	c.r = bufio.NewReader(conn)
	if c.password != "" {
		if _, err := c.doLocked("AUTH", c.password); err != nil {
			c.closeLocked()
			return fmt.Errorf("redis AUTH failed: %w", err)
		}
	}
	if c.db > 0 {
		if _, err := c.doLocked("SELECT", strconv.Itoa(c.db)); err != nil {
			c.closeLocked()
			return fmt.Errorf("redis SELECT failed: %w", err)
		}
	}
	return nil
}

func (c *RedisClient) closeLocked() {
	if c.conn != nil {
		_ = c.conn.Close()
		c.conn = nil
		c.r = nil
	}
}

// Close closes the underlying TCP connection.
func (c *RedisClient) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closeLocked()
	return nil
}

func (c *RedisClient) do(ctx context.Context, args ...string) (any, error) {
	if c == nil {
		return nil, errors.New("redis client not configured")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureConnLocked(ctx); err != nil {
		return nil, err
	}
	val, err := c.doLocked(args...)
	if err != nil && !errors.Is(err, ErrRedisNil) && !strings.HasPrefix(err.Error(), "redis ERR") {
		// Drop broken socket so next call reconnects cleanly.
		c.closeLocked()
	}
	return val, err
}

func (c *RedisClient) doLocked(args ...string) (any, error) {
	if err := c.conn.SetDeadline(time.Now().Add(c.timeout)); err != nil {
		return nil, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "*%d\r\n", len(args))
	for _, a := range args {
		fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(a), a)
	}
	if _, err := io.WriteString(c.conn, b.String()); err != nil {
		return nil, err
	}
	return readRESP(c.r)
}

func readRESP(r *bufio.Reader) (any, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimSuffix(line, "\r\n")
	if len(line) == 0 {
		return nil, errors.New("redis: empty response")
	}
	prefix := line[0]
	payload := line[1:]
	switch prefix {
	case '+':
		return payload, nil
	case '-':
		return nil, fmt.Errorf("redis ERR: %s", payload)
	case ':':
		n, err := strconv.ParseInt(payload, 10, 64)
		return n, err
	case '$':
		length, err := strconv.Atoi(payload)
		if err != nil {
			return nil, err
		}
		if length < 0 {
			return nil, ErrRedisNil
		}
		buf := make([]byte, length+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		return string(buf[:length]), nil
	case '*':
		count, err := strconv.Atoi(payload)
		if err != nil {
			return nil, err
		}
		if count < 0 {
			return nil, ErrRedisNil
		}
		arr := make([]any, count)
		for i := 0; i < count; i++ {
			v, err := readRESP(r)
			if err != nil && !errors.Is(err, ErrRedisNil) {
				return nil, err
			}
			arr[i] = v
		}
		return arr, nil
	default:
		return nil, fmt.Errorf("redis: unexpected prefix %q", prefix)
	}
}

func (c *RedisClient) Ping(ctx context.Context) error {
	_, err := c.do(ctx, "PING")
	return err
}

func (c *RedisClient) Get(ctx context.Context, key string) (string, error) {
	val, err := c.do(ctx, "GET", c.Key(key))
	if err != nil {
		return "", err
	}
	s, ok := val.(string)
	if !ok {
		return "", ErrRedisNil
	}
	return s, nil
}

func (c *RedisClient) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	args := []string{"SET", c.Key(key), value}
	if ttl > 0 {
		secs := int64(ttl.Seconds())
		if secs < 1 {
			secs = 1
		}
		args = append(args, "EX", strconv.FormatInt(secs, 10))
	}
	_, err := c.do(ctx, args...)
	return err
}

func (c *RedisClient) SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	secs := int64(ttl.Seconds())
	if secs < 1 {
		secs = 1
	}
	val, err := c.do(ctx, "SET", c.Key(key), value, "NX", "EX", strconv.FormatInt(secs, 10))
	if errors.Is(err, ErrRedisNil) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	s, _ := val.(string)
	return s == "OK", nil
}

func (c *RedisClient) Del(ctx context.Context, key string) error {
	_, err := c.do(ctx, "DEL", c.Key(key))
	return err
}

func (c *RedisClient) IncrBy(ctx context.Context, key string, delta int64) (int64, error) {
	val, err := c.do(ctx, "INCRBY", c.Key(key), strconv.FormatInt(delta, 10))
	if err != nil {
		return 0, err
	}
	n, _ := val.(int64)
	return n, nil
}

// Enabled reports whether this client is configured with a Redis address.
func (c *RedisClient) Enabled() bool {
	return c != nil && c.addr != ""
}

// Eval executes a Lua script on Redis using prefixed keys.
func (c *RedisClient) Eval(ctx context.Context, script string, keys []string, args ...string) (any, error) {
	cmd := make([]string, 0, 3+len(keys)+len(args))
	cmd = append(cmd, "EVAL", script, strconv.Itoa(len(keys)))
	for _, k := range keys {
		cmd = append(cmd, c.Key(k))
	}
	cmd = append(cmd, args...)
	return c.do(ctx, cmd...)
}
