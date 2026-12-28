package model

// RelayFile stores metadata for an uploaded or generated file used by /v1/files and /v1/batches.
type RelayFile struct {
	ID          string `json:"id" gorm:"primaryKey;size:64"`
	UserID      uint   `json:"user_id" gorm:"index;not null"`
	OrgID       uint   `json:"org_id,omitempty" gorm:"index;not null;default:0"`
	Filename    string `json:"filename" gorm:"size:255;not null"`
	Purpose     string `json:"purpose" gorm:"size:64;not null;default:'batch'"`
	Bytes       int64  `json:"bytes" gorm:"not null;default:0"`
	StoragePath string `json:"-" gorm:"size:512;not null"`
	Status      string `json:"status" gorm:"size:32;not null;default:'processed'"`
	CreatedAt   int64  `json:"created_at" gorm:"index;not null"`
}

// Batch status constants matching OpenAI's /v1/batches API.
const (
	BatchStatusValidating = "validating"
	BatchStatusInProgress = "in_progress"
	BatchStatusCompleted  = "completed"
	BatchStatusFailed     = "failed"
	BatchStatusCancelling = "cancelling"
	BatchStatusCancelled  = "cancelled"
)

// RelayBatch tracks an asynchronous JSONL batch inference job billed at a discounted rate (default 0.5).
type RelayBatch struct {
	ID               string  `json:"id" gorm:"primaryKey;size:64"`
	UserID           uint    `json:"user_id" gorm:"index;not null"`
	OrgID            uint    `json:"org_id,omitempty" gorm:"index;not null;default:0"`
	APIKeyID         int     `json:"api_key_id,omitempty" gorm:"not null;default:0"`
	InputFileID      string  `json:"input_file_id" gorm:"size:64;not null"`
	OutputFileID     string  `json:"output_file_id,omitempty" gorm:"size:64;not null;default:''"`
	ErrorFileID      string  `json:"error_file_id,omitempty" gorm:"size:64;not null;default:''"`
	Endpoint         string  `json:"endpoint" gorm:"size:128;not null;default:'/v1/chat/completions'"`
	CompletionWindow string  `json:"completion_window" gorm:"size:32;not null;default:'24h'"`
	Status           string  `json:"status" gorm:"size:32;index;not null;default:'validating'"`
	TotalCount       int     `json:"total_count" gorm:"not null;default:0"`
	CompletedCount   int     `json:"completed_count" gorm:"not null;default:0"`
	FailedCount      int     `json:"failed_count" gorm:"not null;default:0"`
	DiscountRatio    float64 `json:"discount_ratio" gorm:"type:decimal(6,4);not null;default:0.5"`
	ErrorMessage     string  `json:"error_message,omitempty" gorm:"size:512;not null;default:''"`
	CreatedAt        int64   `json:"created_at" gorm:"index;not null"`
	CompletedAt      int64   `json:"completed_at,omitempty" gorm:"not null;default:0"`
}
