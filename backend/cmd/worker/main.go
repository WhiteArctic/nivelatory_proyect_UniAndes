package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/config"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/convert"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/domain"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/platform/queue"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/platform/storage"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/repository"
	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
)

var errLeaseLost = errors.New("worker lease lost")

type processingError struct {
	code      string
	permanent bool
	err       error
}

func (e *processingError) Error() string { return e.err.Error() }
func (e *processingError) Unwrap() error { return e.err }

func permanentError(code string, err error) error {
	return &processingError{code: code, permanent: true, err: err}
}
func transientError(code string, err error) error {
	return &processingError{code: code, permanent: false, err: err}
}
func errorPolicy(err error) (code string, permanent bool) {
	var pe *processingError
	if errors.As(err, &pe) {
		return pe.code, pe.permanent
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "job_timeout", false
	}
	if errors.Is(err, context.Canceled) {
		return "worker_cancelled", false
	}
	return "conversion_error", false
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	c, err := config.Load()
	if err != nil {
		log.Error("invalid configuration", "error", err)
		os.Exit(1)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	repo, err := repository.Connect(ctx, c.DatabaseURL)
	if err != nil {
		log.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer repo.Close()
	objects, err := storage.Connect(ctx, c)
	if err != nil {
		log.Error("object storage connection failed", "error", err)
		os.Exit(1)
	}
	q, err := queue.Connect(c)
	if err != nil {
		log.Error("queue connection failed", "error", err)
		os.Exit(1)
	}
	defer q.Close()
	if err = q.EnsureWorkerConsumer(); err != nil {
		log.Error("consumer setup failed", "error", err)
		os.Exit(1)
	}
	sub, err := q.JS.PullSubscribe(c.NATSSubject, "workers", nats.BindStream(c.NATSStream))
	if err != nil {
		log.Error("subscribe failed", "error", err)
		os.Exit(1)
	}
	log.Info("worker started",
		"ack_wait", c.NATSAckWait.String(),
		"lease_duration", c.WorkerLeaseDuration.String(),
		"heartbeat_interval", c.WorkerHeartbeatInterval.String(),
		"job_timeout", c.WorkerJobTimeout.String(),
	)
	for ctx.Err() == nil {
		msgs, err := sub.Fetch(1, nats.MaxWait(2*time.Second))
		if errors.Is(err, nats.ErrTimeout) {
			continue
		}
		if err != nil {
			log.Warn("fetch failed", "error", err)
			continue
		}
		for _, msg := range msgs {
			handle(ctx, c, repo, objects, msg, log)
		}
	}
}

func handle(ctx context.Context, c config.Config, repo *repository.Repository, objects *storage.Store, msg *nats.Msg, log *slog.Logger) {
	var event domain.JobMessage
	if err := json.Unmarshal(msg.Data, &event); err != nil || event.JobID == uuid.Nil {
		log.Error("invalid message", "error", err)
		_ = msg.Term()
		return
	}

	leaseToken := uuid.New()
	job, claim, err := repo.ClaimJob(ctx, event.JobID, leaseToken, c.WorkerLeaseDuration)
	if err != nil {
		delay := retryDelay(c.WorkerRetryBaseDelay, c.WorkerRetryMaxDelay, 1)
		log.Warn("claim failed", "job_id", event.JobID, "retry_in", delay.String(), "error", err)
		_ = msg.NakWithDelay(delay)
		return
	}
	if claim.Terminal {
		_ = msg.Ack()
		return
	}
	if !claim.Claimed {
		delay := claim.RetryAfter
		if delay <= 0 {
			delay = c.WorkerHeartbeatInterval
		}
		log.Info("duplicate delivery deferred", "job_id", event.JobID, "retry_in", delay.String())
		_ = msg.NakWithDelay(delay)
		return
	}

	jobCtx, cancelJob := context.WithTimeout(ctx, c.WorkerJobTimeout)
	heartbeatDone := make(chan error, 1)
	go func() {
		heartbeatDone <- heartbeat(jobCtx, cancelJob, c, repo, msg, job.ID, leaseToken)
	}()

	processErr := process(jobCtx, c, repo, objects, job, leaseToken)
	cancelJob()
	heartbeatErr := <-heartbeatDone
	if heartbeatErr != nil && (processErr == nil || errors.Is(processErr, context.Canceled)) {
		processErr = heartbeatErr
	}

	if processErr == nil {
		_ = msg.Ack()
		log.Info("job completed", "job_id", job.ID, "attempt", job.Attempt)
		return
	}
	if errors.Is(processErr, errLeaseLost) {
		// This delivery is stale. A newer lease owns the job or the job is already terminal.
		_ = msg.Ack()
		log.Info("stale worker stopped", "job_id", job.ID, "attempt", job.Attempt)
		return
	}

	code, permanent := errorPolicy(processErr)
	stateCtx, stateCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer stateCancel()

	if permanent || job.Attempt >= job.MaxAttempts {
		updated, updateErr := repo.FailJob(stateCtx, job.ID, leaseToken, code, processErr)
		if updateErr != nil {
			delay := retryDelay(c.WorkerRetryBaseDelay, c.WorkerRetryMaxDelay, job.Attempt)
			log.Warn("persist final failure failed", "job_id", job.ID, "code", code, "retry_in", delay.String(), "error", updateErr)
			_ = msg.NakWithDelay(delay)
			return
		}
		if !updated {
			_ = msg.Ack()
			return
		}
		_ = msg.Ack()
		log.Warn("job failed permanently", "job_id", job.ID, "attempt", job.Attempt, "code", code, "permanent", permanent, "error", processErr)
		return
	}

	updated, updateErr := repo.ReleaseForRetry(stateCtx, job.ID, leaseToken, code, processErr)
	if updateErr != nil {
		delay := retryDelay(c.WorkerRetryBaseDelay, c.WorkerRetryMaxDelay, job.Attempt)
		log.Warn("schedule retry failed", "job_id", job.ID, "code", code, "retry_in", delay.String(), "error", updateErr)
		_ = msg.NakWithDelay(delay)
		return
	}
	if !updated {
		_ = msg.Ack()
		return
	}
	delay := retryDelay(c.WorkerRetryBaseDelay, c.WorkerRetryMaxDelay, job.Attempt)
	log.Warn("job retry scheduled", "job_id", job.ID, "attempt", job.Attempt, "code", code, "retry_in", delay.String(), "error", processErr)
	_ = msg.NakWithDelay(delay)
}

func heartbeat(ctx context.Context, cancelJob context.CancelFunc, c config.Config, repo *repository.Repository, msg *nats.Msg, jobID, leaseToken uuid.UUID) error {
	ticker := time.NewTicker(c.WorkerHeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			heartbeatCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			owned, err := repo.HeartbeatJob(heartbeatCtx, jobID, leaseToken, c.WorkerLeaseDuration)
			cancel()
			if err != nil {
				cancelJob()
				return transientError("lease_heartbeat_failed", fmt.Errorf("extend job lease: %w", err))
			}
			if !owned {
				statusCtx, statusCancel := context.WithTimeout(context.Background(), 5*time.Second)
				current, statusErr := repo.GetJobForWorker(statusCtx, jobID)
				statusCancel()
				if statusErr == nil && (current.Status == "succeeded" || current.Status == "failed") {
					return nil
				}
				cancelJob()
				return errLeaseLost
			}
			if err := msg.InProgress(); err != nil {
				cancelJob()
				return transientError("queue_heartbeat_failed", fmt.Errorf("extend JetStream delivery: %w", err))
			}
		}
	}
}

func process(ctx context.Context, c config.Config, repo *repository.Repository, objects *storage.Store, job domain.Job, leaseToken uuid.UUID) error {
	if c.WorkerProcessingDelay > 0 {
		select {
		case <-time.After(c.WorkerProcessingDelay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	doc, err := repo.GetDocumentForJob(ctx, job.ID)
	if err != nil {
		return transientError("database_error", fmt.Errorf("load document metadata: %w", err))
	}
	original, _, err := objects.Get(ctx, doc.ObjectKey)
	if err != nil {
		return transientError("object_storage_error", fmt.Errorf("get original: %w", err))
	}
	defer original.Close()
	raw, err := io.ReadAll(io.LimitReader(original, c.MaxUploadBytes+1))
	if err != nil {
		return transientError("object_read_error", fmt.Errorf("read original: %w", err))
	}
	if int64(len(raw)) > c.MaxUploadBytes {
		return permanentError("source_too_large", errors.New("original exceeds configured conversion limit"))
	}
	if checksum := sha256.Sum256(raw); hex.EncodeToString(checksum[:]) != doc.SHA256 {
		return permanentError("source_checksum_mismatch", errors.New("original checksum does not match its persisted metadata"))
	}
	if !utf8.Valid(raw) {
		return permanentError("source_invalid_utf8", errors.New("the source must be valid UTF-8 text"))
	}
	temp, err := os.MkdirTemp("", "okf-bundle-*")
	if err != nil {
		return transientError("worker_io_error", fmt.Errorf("create staging directory: %w", err))
	}
	defer os.RemoveAll(temp)
	bundleDir := filepath.Join(temp, "bundle")
	result, err := convert.BuildMarkdownBundle(string(raw), doc.OriginalFilename, bundleDir, time.Now())
	if err != nil {
		return transientError("conversion_error", fmt.Errorf("build bundle: %w", err))
	}
	if c.DemoForceInvalidBundle && strings.HasPrefix(strings.ToLower(doc.OriginalFilename), "invalid-") {
		if err := os.Remove(filepath.Join(bundleDir, "log.md")); err != nil {
			return transientError("worker_io_error", fmt.Errorf("force invalid demo bundle: %w", err))
		}
	}
	validation, err := convert.ValidateBundle(bundleDir)
	if err != nil {
		return permanentError("bundle_invalid", err)
	}
	if err := convert.AppendValidationToLog(bundleDir, validation); err != nil {
		return transientError("worker_io_error", fmt.Errorf("append validation log: %w", err))
	}
	zipPath := filepath.Join(temp, "bundle.zip")
	size, checksum, err := convert.ZipDirectory(bundleDir, zipPath)
	if err != nil {
		return transientError("worker_io_error", fmt.Errorf("zip bundle: %w", err))
	}
	zipFile, err := os.Open(zipPath)
	if err != nil {
		return transientError("worker_io_error", fmt.Errorf("open bundle zip: %w", err))
	}
	key := bundleObjectKey(job, leaseToken)
	_, putErr := objects.Put(ctx, key, zipFile, size, "application/zip")
	closeErr := zipFile.Close()
	if putErr != nil {
		return transientError("object_storage_error", fmt.Errorf("upload bundle: %w", putErr))
	}
	if closeErr != nil {
		_ = objects.Remove(context.Background(), key)
		return transientError("worker_io_error", fmt.Errorf("close bundle zip: %w", closeErr))
	}

	published, err := repo.PublishBundle(ctx, leaseToken, domain.Bundle{
		ID: uuid.New(), JobID: job.ID, OwnerID: job.OwnerID, ObjectKey: key,
		SizeBytes: size, SHA256: checksum, ValidationStatus: validation.Status,
		Warnings: append(validation.Warnings, result.Warnings...),
	})
	if err != nil || !published {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = objects.Remove(cleanupCtx, key)
		cancel()
		if err != nil {
			return transientError("database_error", fmt.Errorf("publish bundle metadata: %w", err))
		}
		return errLeaseLost
	}
	return nil
}

func bundleObjectKey(job domain.Job, leaseToken uuid.UUID) string {
	return fmt.Sprintf("bundles/%s/%s/attempt-%s.zip", job.OwnerID, job.ID, leaseToken)
}

func retryDelay(base, max time.Duration, attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := base
	for i := 1; i < attempt; i++ {
		if delay >= max/2 {
			delay = max
			break
		}
		delay *= 2
	}
	if delay > max {
		delay = max
	}
	// Equal jitter keeps retries spread out while preserving an exponential floor.
	floor := delay / 2
	span := delay - floor
	if span <= 0 {
		return delay
	}
	return floor + time.Duration(rand.Int63n(int64(span)+1))
}
