//go:build integration

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/config"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/domain"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/platform/storage"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/repository"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestStaleWorkerCannotDeletePublishedBundle reproduces the important race:
// execution A loses its lease, execution B publishes the final bundle, then A
// attempts a stale publication. The stale execution must be fenced by the DB
// lease and may only remove its own unique object key, never B's object.
func TestStaleWorkerCannotDeletePublishedBundle(t *testing.T) {
	c, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	repo, err := repository.Connect(ctx, c.DatabaseURL)
	if err != nil {
		t.Fatalf("connect repository: %v", err)
	}
	defer repo.Close()
	objects, err := storage.Connect(ctx, c)
	if err != nil {
		t.Fatalf("connect object storage: %v", err)
	}
	pool, err := pgxpool.New(ctx, c.DatabaseURL)
	if err != nil {
		t.Fatalf("connect verification pool: %v", err)
	}
	defer pool.Close()

	ownerID, documentID, jobID := uuid.New(), uuid.New(), uuid.New()
	if _, err = pool.Exec(ctx, `INSERT INTO users (id,email,password_hash) VALUES ($1,$2,$3)`, ownerID, fmt.Sprintf("integration-%s@example.com", ownerID), "not-used"); err != nil {
		t.Fatalf("insert user: %v", err)
	}
	defer pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, ownerID)
	if _, err = pool.Exec(ctx, `INSERT INTO documents (id,owner_id,object_key,original_filename,media_type,size_bytes,sha256) VALUES ($1,$2,$3,$4,$5,$6,$7)`, documentID, ownerID, "integration/original/"+documentID.String(), "race.md", "text/markdown", 1, strings64("a")); err != nil {
		t.Fatalf("insert document: %v", err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO jobs (id,owner_id,document_id,status,max_attempts) VALUES ($1,$2,$3,'queued',3)`, jobID, ownerID, documentID); err != nil {
		t.Fatalf("insert job: %v", err)
	}

	firstLease := uuid.New()
	firstJob, firstClaim, err := repo.ClaimJob(ctx, jobID, firstLease, 150*time.Millisecond)
	if err != nil || !firstClaim.Claimed {
		t.Fatalf("first claim failed: claimed=%v err=%v", firstClaim.Claimed, err)
	}
	time.Sleep(250 * time.Millisecond)

	secondLease := uuid.New()
	secondJob, secondClaim, err := repo.ClaimJob(ctx, jobID, secondLease, time.Minute)
	if err != nil || !secondClaim.Claimed {
		t.Fatalf("second claim after lease expiry failed: claimed=%v err=%v", secondClaim.Claimed, err)
	}

	duplicateLease := uuid.New()
	_, duplicateClaim, err := repo.ClaimJob(ctx, jobID, duplicateLease, time.Minute)
	if err != nil {
		t.Fatalf("duplicate claim check failed: %v", err)
	}
	if duplicateClaim.Claimed || duplicateClaim.Terminal || duplicateClaim.RetryAfter <= 0 {
		t.Fatalf("active lease must defer a concurrent duplicate, got %+v", duplicateClaim)
	}

	winnerKey := bundleObjectKey(secondJob, secondLease)
	loserKey := bundleObjectKey(firstJob, firstLease)
	defer objects.Remove(context.Background(), winnerKey)
	defer objects.Remove(context.Background(), loserKey)

	winnerBytes := []byte("winner-bundle")
	if _, err = objects.Put(ctx, winnerKey, bytes.NewReader(winnerBytes), int64(len(winnerBytes)), "application/zip"); err != nil {
		t.Fatalf("upload winner object: %v", err)
	}
	winnerPublished, err := repo.PublishBundle(ctx, secondLease, domain.Bundle{
		ID: uuid.New(), JobID: jobID, OwnerID: ownerID, ObjectKey: winnerKey,
		SizeBytes: int64(len(winnerBytes)), SHA256: strings64("b"), ValidationStatus: "valid", Warnings: []string{},
	})
	if err != nil || !winnerPublished {
		t.Fatalf("winner publication failed: published=%v err=%v", winnerPublished, err)
	}

	loserBytes := []byte("stale-bundle")
	if _, err = objects.Put(ctx, loserKey, bytes.NewReader(loserBytes), int64(len(loserBytes)), "application/zip"); err != nil {
		t.Fatalf("upload stale object: %v", err)
	}
	stalePublished, err := repo.PublishBundle(ctx, firstLease, domain.Bundle{
		ID: uuid.New(), JobID: jobID, OwnerID: ownerID, ObjectKey: loserKey,
		SizeBytes: int64(len(loserBytes)), SHA256: strings64("c"), ValidationStatus: "valid", Warnings: []string{},
	})
	if err != nil {
		t.Fatalf("stale publication returned error: %v", err)
	}
	if stalePublished {
		t.Fatal("stale worker unexpectedly published a second bundle")
	}
	if err = objects.Remove(ctx, loserKey); err != nil {
		t.Fatalf("cleanup stale object: %v", err)
	}

	finalJob, err := repo.GetJobForWorker(ctx, jobID)
	if err != nil {
		t.Fatalf("read final job: %v", err)
	}
	if finalJob.Status != "succeeded" || finalJob.Bundle == nil {
		t.Fatalf("unexpected final job: status=%s bundle=%v", finalJob.Status, finalJob.Bundle)
	}
	if finalJob.Bundle.ObjectKey != winnerKey {
		t.Fatalf("winner key changed: got %q want %q", finalJob.Bundle.ObjectKey, winnerKey)
	}

	winner, _, err := objects.Get(ctx, winnerKey)
	if err != nil {
		t.Fatalf("winner object disappeared: %v", err)
	}
	got, readErr := io.ReadAll(winner)
	winner.Close()
	if readErr != nil {
		t.Fatalf("read winner object: %v", readErr)
	}
	if !bytes.Equal(got, winnerBytes) {
		t.Fatalf("winner object was overwritten: got %q want %q", got, winnerBytes)
	}

	if stale, _, err := objects.Get(ctx, loserKey); err == nil {
		stale.Close()
		t.Fatal("stale attempt object should have been removed")
	}

	var bundleCount int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM bundles WHERE job_id=$1`, jobID).Scan(&bundleCount); err != nil {
		t.Fatalf("count bundles: %v", err)
	}
	if bundleCount != 1 {
		t.Fatalf("expected exactly one bundle row, got %d", bundleCount)
	}
}

func strings64(ch string) string {
	out := ""
	for len(out) < 64 {
		out += ch
	}
	return out[:64]
}
