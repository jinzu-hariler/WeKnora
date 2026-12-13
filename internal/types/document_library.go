package types

import "time"

// DocumentLibraryDocument is the stable identity shared by a document's
// immutable uploaded versions.
type DocumentLibraryDocument struct {
	ID             string    `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID       uint64    `json:"tenant_id" gorm:"not null;index"`
	Title          string    `json:"title" gorm:"type:varchar(512);not null"`
	CurrentVersion int       `json:"current_version" gorm:"not null;default:0"`
	Tags           string    `json:"tags" gorm:"type:text;not null;default:'[]'"`
	CreatedBy      string    `json:"created_by" gorm:"type:varchar(36);not null;default:''"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (DocumentLibraryDocument) TableName() string { return "document_library_documents" }

// DocumentLibraryVersion points at an immutable object in remote file storage.
// SearchTextPath stores a searchable text copy outside the relational database.
type DocumentLibraryVersion struct {
	ID             string    `json:"id" gorm:"type:varchar(36);primaryKey"`
	DocumentID     string    `json:"document_id" gorm:"type:varchar(36);not null;uniqueIndex:idx_doc_library_version"`
	TenantID       uint64    `json:"tenant_id" gorm:"not null;index"`
	Version        int       `json:"version" gorm:"not null;uniqueIndex:idx_doc_library_version"`
	FileName       string    `json:"file_name" gorm:"type:varchar(512);not null"`
	FileType       string    `json:"file_type" gorm:"type:varchar(32);not null;default:''"`
	FileSize       int64     `json:"file_size" gorm:"not null;default:0"`
	FileHash       string    `json:"file_hash" gorm:"type:varchar(64);not null;default:'';index"`
	ObjectPath     string    `json:"object_path" gorm:"type:text;not null"`
	SearchTextPath string    `json:"search_text_path,omitempty" gorm:"type:text;not null;default:''"`
	ParseStatus    string    `json:"parse_status" gorm:"type:varchar(32);not null;default:'ready'"`
	CreatedBy      string    `json:"created_by" gorm:"type:varchar(36);not null;default:''"`
	CreatedAt      time.Time `json:"created_at"`
}

func (DocumentLibraryVersion) TableName() string { return "document_library_versions" }

// DocumentLibraryTerm is an inverted-index entry used to retrieve a small set
// of candidate documents before comparing their extracted text.
type DocumentLibraryTerm struct {
	TenantID   uint64 `json:"tenant_id" gorm:"primaryKey"`
	DocumentID string `json:"document_id" gorm:"type:varchar(36);primaryKey"`
	Version    int    `json:"version" gorm:"primaryKey"`
	Term       string `json:"term" gorm:"type:varchar(128);primaryKey;index"`
}

func (DocumentLibraryTerm) TableName() string { return "document_library_terms" }

// DocumentLibraryLink tracks which version a knowledge base has indexed.
type DocumentLibraryLink struct {
	ID              string    `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID        uint64    `json:"tenant_id" gorm:"not null;index"`
	DocumentID      string    `json:"document_id" gorm:"type:varchar(36);not null;uniqueIndex:idx_doc_library_link"`
	KnowledgeBaseID string    `json:"knowledge_base_id" gorm:"type:varchar(36);not null;uniqueIndex:idx_doc_library_link"`
	KnowledgeID     string    `json:"knowledge_id" gorm:"type:varchar(36);not null;default:''"`
	SyncedVersion   int       `json:"synced_version" gorm:"not null;default:0"`
	PendingVersion  int       `json:"pending_version" gorm:"not null;default:0"`
	SyncStatus      string    `json:"sync_status" gorm:"type:varchar(32);not null;default:'pending'"`
	LastError       string    `json:"last_error,omitempty" gorm:"type:text;not null;default:''"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func (DocumentLibraryLink) TableName() string { return "document_library_links" }
