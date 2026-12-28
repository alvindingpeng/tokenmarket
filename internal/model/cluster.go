package model

// ClusterLease coordinates leader election across multiple Switchyard instances
// sharing the same SQL database (PostgreSQL, MySQL, or SQLite).
type ClusterLease struct {
	Name        string `json:"name" gorm:"primaryKey;size:64"`
	OwnerID     string `json:"owner_id" gorm:"size:128;not null"`
	ExpiresAt   int64  `json:"expires_at" gorm:"index;not null"`
	HeartbeatAt int64  `json:"heartbeat_at" gorm:"not null"`
}
