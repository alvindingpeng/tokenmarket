package cluster

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/alvindingpeng/switchyard/internal/conf"
	"github.com/alvindingpeng/switchyard/internal/db"
	"github.com/alvindingpeng/switchyard/internal/model"
	"github.com/charmbracelet/log"
	"gorm.io/gorm"
)

// ClusterStatus summarizes the node's HA / leader election state.
type ClusterStatus struct {
	InstanceID     string `json:"instance_id"`
	HAEnabled      bool   `json:"ha_enabled"`
	RedisEnabled   bool   `json:"redis_enabled"`
	RedisConnected bool   `json:"redis_connected"`
	IsLeader       bool   `json:"is_leader"`
	LeaderOwner    string `json:"leader_owner"`
	LeaseName      string `json:"lease_name"`
	LeaseSeconds   int    `json:"lease_seconds"`
	DBDialect      string `json:"db_dialect"`
}

// Elector manages leadership for background scheduled jobs using Redis (if available)
// or atomic SQL lease rows in cluster_leases.
type Elector struct {
	leaseName    string
	instanceID   string
	haEnabled    bool
	leaseSeconds int64
	redis        *RedisClient

	isLeader    atomic.Bool
	leaderOwner atomic.Value // string
	cancel      context.CancelFunc
	mu          sync.Mutex
}

var (
	globalMu      sync.RWMutex
	globalElector *Elector
	globalRedis   *RedisClient
	drainingFlag  atomic.Bool
)

// SetDraining marks whether this instance is draining traffic before shutdown.
func SetDraining(v bool) { drainingFlag.Store(v) }

// IsDraining reports whether this instance is currently draining traffic.
func IsDraining() bool { return drainingFlag.Load() }

func generateInstanceID() string {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		host = "node"
	}
	buf := make([]byte, 4)
	_, _ = rand.Read(buf)
	return fmt.Sprintf("%s-%s", host, hex.EncodeToString(buf))
}

// NewElector builds a new Elector instance.
func NewElector(leaseName, instanceID string, haEnabled bool, leaseSeconds int, redisClient *RedisClient) *Elector {
	if leaseName == "" {
		leaseName = "scheduler"
	}
	if strings.TrimSpace(instanceID) == "" {
		instanceID = generateInstanceID()
	}
	if leaseSeconds < 5 {
		leaseSeconds = 30
	}
	e := &Elector{
		leaseName:    leaseName,
		instanceID:   instanceID,
		haEnabled:    haEnabled,
		leaseSeconds: int64(leaseSeconds),
		redis:        redisClient,
	}
	if !haEnabled {
		e.isLeader.Store(true)
		e.leaderOwner.Store(instanceID)
	} else {
		e.leaderOwner.Store("")
	}
	return e
}

// Init initializes the process-wide Redis client and leader elector from conf.AppConfig.
func Init(ctx context.Context) *Elector {
	rc := NewRedisClient(
		conf.AppConfig.Redis.Addr,
		conf.AppConfig.Redis.Password,
		conf.AppConfig.Redis.DB,
		conf.AppConfig.Redis.KeyPrefix,
	)
	if rc != nil {
		if err := rc.Ping(ctx); err != nil {
			log.Warnf("redis ping failed (continuing with DB fallback): %v", err)
		} else {
			log.Infof("redis connected: %s (db=%d)", conf.AppConfig.Redis.Addr, conf.AppConfig.Redis.DB)
		}
	}
	e := NewElector(
		"scheduler",
		conf.AppConfig.Cluster.InstanceID,
		conf.AppConfig.Cluster.Enabled,
		conf.AppConfig.Cluster.LeaderLeaseSeconds,
		rc,
	)
	e.Start(ctx)
	globalMu.Lock()
	globalRedis = rc
	globalElector = e
	globalMu.Unlock()
	return e
}

// Default returns the global Elector (or a single-node default if Init was not called).
func Default() *Elector {
	globalMu.RLock()
	e := globalElector
	globalMu.RUnlock()
	if e != nil {
		return e
	}
	return NewElector("scheduler", "standalone", false, 30, nil)
}

// Redis returns the configured global Redis client, or nil if disabled.
func Redis() *RedisClient {
	globalMu.RLock()
	defer globalMu.RUnlock()
	return globalRedis
}

// IsLeader reports whether this instance currently holds the scheduler lease.
func IsLeader() bool {
	return Default().IsLeader()
}

// InstanceID returns the active instance identifier.
func InstanceID() string {
	return Default().instanceID
}

// Status returns the current HA status snapshot.
func Status(ctx context.Context) ClusterStatus {
	e := Default()
	redisOK := false
	if e.redis != nil {
		pCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		redisOK = e.redis.Ping(pCtx) == nil
		cancel()
	}
	dialect := ""
	if conn := db.GetDB(); conn != nil && conn.Dialector != nil {
		dialect = conn.Dialector.Name()
	}
	owner, _ := e.leaderOwner.Load().(string)
	return ClusterStatus{
		InstanceID:     e.instanceID,
		HAEnabled:      e.haEnabled,
		RedisEnabled:   e.redis != nil,
		RedisConnected: redisOK,
		IsLeader:       e.isLeader.Load(),
		LeaderOwner:    owner,
		LeaseName:      e.leaseName,
		LeaseSeconds:   int(e.leaseSeconds),
		DBDialect:      dialect,
	}
}

// Close stops leader renewal and closes the global Redis connection.
func Close() error {
	globalMu.Lock()
	e := globalElector
	rc := globalRedis
	globalElector = nil
	globalRedis = nil
	globalMu.Unlock()
	if e != nil {
		e.Stop()
	}
	if rc != nil {
		return rc.Close()
	}
	return nil
}

// IsLeader returns this elector's leadership state.
func (e *Elector) IsLeader() bool {
	return e.isLeader.Load()
}

// Start runs leader acquisition immediately and renews every leaseSeconds/3.
func (e *Elector) Start(parent context.Context) {
	if !e.haEnabled {
		e.isLeader.Store(true)
		e.leaderOwner.Store(e.instanceID)
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	e.cancel = cancel
	_ = e.TryAcquireOrRenew(ctx)
	interval := time.Duration(e.leaseSeconds) * time.Second / 3
	if interval < 2*time.Second {
		interval = 2 * time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				e.release(context.Background())
				return
			case <-ticker.C:
				_ = e.TryAcquireOrRenew(ctx)
			}
		}
	}()
}

// Stop terminates background renewal and relinquishes the lease.
func (e *Elector) Stop() {
	e.mu.Lock()
	cancel := e.cancel
	e.cancel = nil
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// TryAcquireOrRenew attempts to acquire or renew leadership once.
func (e *Elector) TryAcquireOrRenew(ctx context.Context) bool {
	if !e.haEnabled {
		e.isLeader.Store(true)
		e.leaderOwner.Store(e.instanceID)
		return true
	}
	if e.redis != nil {
		if won, err := e.tryRedis(ctx); err == nil {
			e.isLeader.Store(won)
			return won
		}
	}
	won := e.tryDB(ctx)
	e.isLeader.Store(won)
	return won
}

func (e *Elector) tryRedis(ctx context.Context) (bool, error) {
	key := "leader:" + e.leaseName
	ttl := time.Duration(e.leaseSeconds) * time.Second
	ok, err := e.redis.SetNX(ctx, key, e.instanceID, ttl)
	if err != nil {
		return false, err
	}
	if ok {
		e.leaderOwner.Store(e.instanceID)
		return true, nil
	}
	cur, err := e.redis.Get(ctx, key)
	if err != nil {
		return false, err
	}
	e.leaderOwner.Store(cur)
	if cur == e.instanceID {
		if err := e.redis.Set(ctx, key, e.instanceID, ttl); err == nil {
			return true, nil
		}
	}
	return false, nil
}

func (e *Elector) tryDB(ctx context.Context) bool {
	conn := db.GetDB()
	if conn == nil {
		return false
	}
	now := time.Now().Unix()
	expires := now + e.leaseSeconds
	var won bool
	err := conn.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := db.AcquireWriteLock(tx); err != nil {
			return err
		}
		res := tx.Exec(
			"UPDATE cluster_leases SET owner_id = ?, expires_at = ?, heartbeat_at = ? WHERE name = ? AND (owner_id = ? OR expires_at <= ?)",
			e.instanceID, expires, now, e.leaseName, e.instanceID, now,
		)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected > 0 {
			won = true
			return nil
		}
		var existing model.ClusterLease
		if err := tx.Where("name = ?", e.leaseName).First(&existing).Error; err == nil {
			e.leaderOwner.Store(existing.OwnerID)
			won = existing.OwnerID == e.instanceID && existing.ExpiresAt > now
			return nil
		}
		row := model.ClusterLease{
			Name:        e.leaseName,
			OwnerID:     e.instanceID,
			ExpiresAt:   expires,
			HeartbeatAt: now,
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		won = true
		return nil
	})
	if err != nil {
		return false
	}
	if won {
		e.leaderOwner.Store(e.instanceID)
	}
	return won
}

func (e *Elector) release(ctx context.Context) {
	if !e.isLeader.Load() {
		return
	}
	e.isLeader.Store(false)
	if e.redis != nil {
		key := "leader:" + e.leaseName
		if cur, err := e.redis.Get(ctx, key); err == nil && cur == e.instanceID {
			_ = e.redis.Del(ctx, key)
		}
	}
	if conn := db.GetDB(); conn != nil {
		_ = conn.WithContext(ctx).
			Where("name = ? AND owner_id = ?", e.leaseName, e.instanceID).
			Delete(&model.ClusterLease{}).Error
	}
}
