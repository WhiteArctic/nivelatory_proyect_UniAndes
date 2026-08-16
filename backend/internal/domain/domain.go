package domain

import (
	"github.com/google/uuid"
	"time"
)

type User struct {
	ID           uuid.UUID `json:"id"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
}
type Document struct {
	ID               uuid.UUID `json:"id"`
	OwnerID          uuid.UUID `json:"owner_id"`
	ObjectKey        string    `json:"-"`
	OriginalFilename string    `json:"original_filename"`
	MediaType        string    `json:"media_type"`
	SHA256           string    `json:"sha256"`
	SizeBytes        int64     `json:"size_bytes"`
	CreatedAt        time.Time `json:"created_at"`
}
type Job struct {
	ID           uuid.UUID  `json:"id"`
	OwnerID      uuid.UUID  `json:"-"`
	DocumentID   uuid.UUID  `json:"document_id"`
	Status       string     `json:"status"`
	Attempt      int        `json:"attempt"`
	MaxAttempts  int        `json:"max_attempts"`
	ErrorCode    *string    `json:"error_code,omitempty"`
	ErrorMessage *string    `json:"error_message,omitempty"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	CompletedAt  *time.Time `json:"completed_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	Bundle       *Bundle    `json:"bundle,omitempty"`
}
type Bundle struct {
	ID               uuid.UUID `json:"id"`
	JobID            uuid.UUID `json:"job_id"`
	OwnerID          uuid.UUID `json:"-"`
	ObjectKey        string    `json:"-"`
	SHA256           string    `json:"sha256"`
	ValidationStatus string    `json:"validation_status"`
	SizeBytes        int64     `json:"size_bytes"`
	Warnings         []string  `json:"warnings"`
	CreatedAt        time.Time `json:"created_at"`
}
type JobMessage struct {
	JobID uuid.UUID `json:"job_id"`
}
type OutboxEvent struct {
	ID      uuid.UUID
	Topic   string
	Payload []byte
}
