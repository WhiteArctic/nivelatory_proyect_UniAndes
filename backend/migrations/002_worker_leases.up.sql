-- Worker leases make processing ownership explicit. A stale delivery may only
-- reclaim a processing job after the previous lease expired.
ALTER TABLE jobs
    ADD COLUMN lease_token UUID,
    ADD COLUMN lease_expires_at TIMESTAMPTZ;

CREATE INDEX jobs_processing_lease_idx
    ON jobs(lease_expires_at)
    WHERE status = 'processing';
