package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/domain"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrNotFound = errors.New("not found")

type Repository struct{ pool *pgxpool.Pool }

type ClaimResult struct {
	Claimed    bool
	Terminal   bool
	RetryAfter time.Duration
}

func New(pool *pgxpool.Pool) *Repository { return &Repository{pool: pool} }
func (r *Repository) Close()             { r.pool.Close() }

func Connect(ctx context.Context, databaseURL string) (*Repository, error) {
	p, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err = p.Ping(pingCtx); err != nil {
		p.Close()
		return nil, err
	}
	return New(p), nil
}

func (r *Repository) CreateUser(ctx context.Context, user domain.User) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO users (id,email,password_hash) VALUES ($1,$2,$3)`, user.ID, user.Email, user.PasswordHash)
	return err
}
func (r *Repository) FindUserByEmail(ctx context.Context, email string) (domain.User, error) {
	var u domain.User
	err := r.pool.QueryRow(ctx, `SELECT id,email,password_hash,created_at FROM users WHERE email=$1`, email).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, ErrNotFound
	}
	return u, err
}
func (r *Repository) FindUserByID(ctx context.Context, id uuid.UUID) (domain.User, error) {
	var u domain.User
	err := r.pool.QueryRow(ctx, `SELECT id,email,password_hash,created_at FROM users WHERE id=$1`, id).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, ErrNotFound
	}
	return u, err
}

func (r *Repository) CreateDocumentJobAndOutbox(ctx context.Context, doc domain.Document, job domain.Job, message domain.JobMessage, topic string) error {
	payload, err := json.Marshal(message)
	if err != nil {
		return err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO documents (id,owner_id,object_key,original_filename,media_type,size_bytes,sha256) VALUES ($1,$2,$3,$4,$5,$6,$7)`, doc.ID, doc.OwnerID, doc.ObjectKey, doc.OriginalFilename, doc.MediaType, doc.SizeBytes, doc.SHA256)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO jobs (id,owner_id,document_id,status,max_attempts) VALUES ($1,$2,$3,'queued',$4)`, job.ID, job.OwnerID, job.DocumentID, job.MaxAttempts)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO job_events (job_id,event_type,detail) VALUES ($1,'queued',jsonb_build_object('source','upload'))`, job.ID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO outbox_events (id,topic,payload) VALUES ($1,$2,$3)`, uuid.New(), topic, payload)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *Repository) GetJobForOwner(ctx context.Context, jobID, ownerID uuid.UUID) (domain.Job, error) {
	return r.getJob(ctx, `WHERE j.id=$1 AND j.owner_id=$2`, jobID, ownerID)
}
func (r *Repository) GetJobForWorker(ctx context.Context, jobID uuid.UUID) (domain.Job, error) {
	return r.getJob(ctx, `WHERE j.id=$1`, jobID)
}
func (r *Repository) getJob(ctx context.Context, where string, args ...any) (domain.Job, error) {
	var j domain.Job
	q := `SELECT j.id,j.owner_id,j.document_id,j.status,j.attempt,j.max_attempts,j.error_code,j.error_message,j.started_at,j.completed_at,j.created_at,j.updated_at FROM jobs j ` + where
	err := r.pool.QueryRow(ctx, q, args...).Scan(&j.ID, &j.OwnerID, &j.DocumentID, &j.Status, &j.Attempt, &j.MaxAttempts, &j.ErrorCode, &j.ErrorMessage, &j.StartedAt, &j.CompletedAt, &j.CreatedAt, &j.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Job{}, ErrNotFound
	}
	if err != nil {
		return domain.Job{}, err
	}
	var b domain.Bundle
	var warnings []byte
	err = r.pool.QueryRow(ctx, `SELECT id,job_id,owner_id,object_key,size_bytes,sha256,validation_status,warnings,created_at FROM bundles WHERE job_id=$1`, j.ID).Scan(&b.ID, &b.JobID, &b.OwnerID, &b.ObjectKey, &b.SizeBytes, &b.SHA256, &b.ValidationStatus, &warnings, &b.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return j, nil
	}
	if err != nil {
		return domain.Job{}, err
	}
	if err := json.Unmarshal(warnings, &b.Warnings); err != nil {
		return domain.Job{}, err
	}
	j.Bundle = &b
	return j, nil
}

func (r *Repository) ListJobsForOwner(ctx context.Context, ownerID uuid.UUID, limit int) ([]domain.Job, error) {
	rows, err := r.pool.Query(ctx, `SELECT j.id,j.owner_id,j.document_id,j.status,j.attempt,j.max_attempts,j.error_code,j.error_message,j.started_at,j.completed_at,j.created_at,j.updated_at
FROM jobs j WHERE j.owner_id=$1 ORDER BY j.created_at DESC LIMIT $2`, ownerID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := make([]domain.Job, 0)
	for rows.Next() {
		var j domain.Job
		if err := rows.Scan(&j.ID, &j.OwnerID, &j.DocumentID, &j.Status, &j.Attempt, &j.MaxAttempts, &j.ErrorCode, &j.ErrorMessage, &j.StartedAt, &j.CompletedAt, &j.CreatedAt, &j.UpdatedAt); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

func (r *Repository) GetDocumentForJob(ctx context.Context, jobID uuid.UUID) (domain.Document, error) {
	var d domain.Document
	err := r.pool.QueryRow(ctx, `SELECT d.id,d.owner_id,d.object_key,d.original_filename,d.media_type,d.size_bytes,d.sha256,d.created_at FROM documents d JOIN jobs j ON j.document_id=d.id WHERE j.id=$1`, jobID).Scan(&d.ID, &d.OwnerID, &d.ObjectKey, &d.OriginalFilename, &d.MediaType, &d.SizeBytes, &d.SHA256, &d.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Document{}, ErrNotFound
	}
	return d, err
}

// ClaimJob grants a time-bounded lease to exactly one worker execution. A
// processing job can only be reclaimed after its lease expires. The caller
// must keep both this DB lease and the JetStream delivery alive with a
// heartbeat while processing.
func (r *Repository) ClaimJob(ctx context.Context, jobID, leaseToken uuid.UUID, leaseDuration time.Duration) (domain.Job, ClaimResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.Job{}, ClaimResult{}, err
	}
	defer tx.Rollback(ctx)

	var j domain.Job
	err = tx.QueryRow(ctx, `UPDATE jobs
SET status='processing',
    attempt=attempt+1,
    started_at=COALESCE(started_at,now()),
    updated_at=now(),
    error_code=NULL,
    error_message=NULL,
    lease_token=$2,
    lease_expires_at=now() + ($3::double precision * interval '1 millisecond')
WHERE id=$1
  AND attempt < max_attempts
  AND (
      status='queued'
      OR (status='processing' AND (lease_expires_at IS NULL OR lease_expires_at <= now()))
  )
RETURNING id,owner_id,document_id,status,attempt,max_attempts,error_code,error_message,started_at,completed_at,created_at,updated_at`,
		jobID, leaseToken, leaseDuration.Milliseconds()).Scan(&j.ID, &j.OwnerID, &j.DocumentID, &j.Status, &j.Attempt, &j.MaxAttempts, &j.ErrorCode, &j.ErrorMessage, &j.StartedAt, &j.CompletedAt, &j.CreatedAt, &j.UpdatedAt)
	if err == nil {
		if _, err = tx.Exec(ctx, `INSERT INTO job_events (job_id,event_type,detail) VALUES ($1,'processing',jsonb_build_object('attempt',$2,'lease_token',$3))`, jobID, j.Attempt, leaseToken.String()); err != nil {
			return domain.Job{}, ClaimResult{}, err
		}
		if err = tx.Commit(ctx); err != nil {
			return domain.Job{}, ClaimResult{}, err
		}
		return j, ClaimResult{Claimed: true}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return domain.Job{}, ClaimResult{}, err
	}
	if err = tx.Rollback(ctx); err != nil {
		return domain.Job{}, ClaimResult{}, err
	}

	var status string
	var attempt, maxAttempts int
	var leaseExpiresAt *time.Time
	err = r.pool.QueryRow(ctx, `SELECT status,attempt,max_attempts,lease_expires_at FROM jobs WHERE id=$1`, jobID).Scan(&status, &attempt, &maxAttempts, &leaseExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		// A message for a non-existent job can never become actionable.
		return domain.Job{}, ClaimResult{Terminal: true}, nil
	}
	if err != nil {
		return domain.Job{}, ClaimResult{}, err
	}
	if status == "succeeded" || status == "failed" || attempt >= maxAttempts {
		return domain.Job{}, ClaimResult{Terminal: true}, nil
	}
	if status == "processing" {
		retryAfter := time.Second
		if leaseExpiresAt != nil {
			retryAfter = time.Until(*leaseExpiresAt)
			if retryAfter < time.Second {
				retryAfter = time.Second
			}
		}
		return domain.Job{}, ClaimResult{RetryAfter: retryAfter}, nil
	}
	return domain.Job{}, ClaimResult{RetryAfter: time.Second}, nil
}

// HeartbeatJob extends the current execution lease. A false result means this
// worker no longer owns the job and must not publish, retry, or fail it.
func (r *Repository) HeartbeatJob(ctx context.Context, jobID, leaseToken uuid.UUID, leaseDuration time.Duration) (bool, error) {
	tag, err := r.pool.Exec(ctx, `UPDATE jobs
SET lease_expires_at=now() + ($3::double precision * interval '1 millisecond'), updated_at=now()
WHERE id=$1 AND status='processing' AND lease_token=$2`, jobID, leaseToken, leaseDuration.Milliseconds())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (r *Repository) ReleaseForRetry(ctx context.Context, jobID, leaseToken uuid.UUID, code string, cause error) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE jobs
SET status='queued',error_code=$3,error_message=$4,updated_at=now(),lease_token=NULL,lease_expires_at=NULL
WHERE id=$1 AND status='processing' AND lease_token=$2`, jobID, leaseToken, code, truncated(cause.Error(), 500))
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	_, err = tx.Exec(ctx, `INSERT INTO job_events (job_id,event_type,detail) VALUES ($1,'retry_scheduled',jsonb_build_object('code',$2,'reason',$3))`, jobID, code, truncated(cause.Error(), 500))
	if err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
func (r *Repository) FailJob(ctx context.Context, jobID, leaseToken uuid.UUID, code string, cause error) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE jobs
SET status='failed',error_code=$3,error_message=$4,completed_at=now(),updated_at=now(),lease_token=NULL,lease_expires_at=NULL
WHERE id=$1 AND status='processing' AND lease_token=$2`, jobID, leaseToken, code, truncated(cause.Error(), 500))
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	_, err = tx.Exec(ctx, `INSERT INTO job_events (job_id,event_type,detail) VALUES ($1,'failed',jsonb_build_object('code',$2,'reason',$3))`, jobID, code, truncated(cause.Error(), 500))
	if err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// PublishBundle is lease-fenced: only the worker execution holding the current
// lease can transition the job to succeeded and persist the bundle metadata.
// The bundle object key is unique per execution, so a stale worker can only
// delete its own temporary/publish attempt object.
func (r *Repository) PublishBundle(ctx context.Context, leaseToken uuid.UUID, bundle domain.Bundle) (bool, error) {
	warnings, err := json.Marshal(bundle.Warnings)
	if err != nil {
		return false, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	tag, err := tx.Exec(ctx, `UPDATE jobs
SET status='succeeded',completed_at=now(),updated_at=now(),error_code=NULL,error_message=NULL,lease_token=NULL,lease_expires_at=NULL
WHERE id=$1 AND status='processing' AND lease_token=$2`, bundle.JobID, leaseToken)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}

	tag, err = tx.Exec(ctx, `INSERT INTO bundles (id,job_id,owner_id,object_key,size_bytes,sha256,validation_status,warnings)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
ON CONFLICT (job_id) DO NOTHING`, bundle.ID, bundle.JobID, bundle.OwnerID, bundle.ObjectKey, bundle.SizeBytes, bundle.SHA256, bundle.ValidationStatus, warnings)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		// Roll back the succeeded transition if another publication already won.
		return false, nil
	}
	_, err = tx.Exec(ctx, `INSERT INTO job_events (job_id,event_type,detail) VALUES ($1,'published',jsonb_build_object('validation_status',$2,'object_key',$3))`, bundle.JobID, bundle.ValidationStatus, bundle.ObjectKey)
	if err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (r *Repository) FetchPendingOutbox(ctx context.Context, limit int) ([]domain.OutboxEvent, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT id,topic,payload FROM outbox_events WHERE published_at IS NULL ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []domain.OutboxEvent{}
	for rows.Next() {
		var e domain.OutboxEvent
		if err = rows.Scan(&e.ID, &e.Topic, &e.Payload); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	// Locks are intentionally held only for selection. Duplicate publishing is
	// safe because workers use a fenced DB lease and idempotent final publish.
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return events, nil
}
func (r *Repository) MarkOutboxPublished(ctx context.Context, id uuid.UUID) error {
	_, err := r.pool.Exec(ctx, `UPDATE outbox_events SET published_at=now(),attempts=attempts+1,last_error=NULL WHERE id=$1 AND published_at IS NULL`, id)
	return err
}
func (r *Repository) MarkOutboxError(ctx context.Context, id uuid.UUID, cause error) error {
	_, err := r.pool.Exec(ctx, `UPDATE outbox_events SET attempts=attempts+1,last_error=$2 WHERE id=$1 AND published_at IS NULL`, id, truncated(cause.Error(), 500))
	return err
}
func truncated(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return fmt.Sprintf("%s...", s[:n-3])
}
