package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	AppEnv                  string
	HTTPAddr                string
	DatabaseURL             string
	NATSURL                 string
	NATSStream              string
	NATSSubject             string
	NATSAckWait             time.Duration
	MinIOEndpoint           string
	MinIOAccessKey          string
	MinIOSecretKey          string
	MinIOBucket             string
	MinIOUseSSL             bool
	JWTSecret               string
	MaxUploadBytes          int64
	JobMaxAttempts          int
	WorkerProcessingDelay   time.Duration
	WorkerLeaseDuration     time.Duration
	WorkerHeartbeatInterval time.Duration
	WorkerJobTimeout        time.Duration
	WorkerRetryBaseDelay    time.Duration
	WorkerRetryMaxDelay     time.Duration
	DemoForceInvalidBundle  bool
}

func Load() (Config, error) {
	maxBytes, err := envInt64("MAX_UPLOAD_BYTES", 10*1024*1024)
	if err != nil || maxBytes <= 0 {
		return Config{}, fmt.Errorf("MAX_UPLOAD_BYTES must be a positive integer")
	}
	maxAttempts, err := envInt("JOB_MAX_ATTEMPTS", 3)
	if err != nil || maxAttempts < 1 || maxAttempts > 10 {
		return Config{}, fmt.Errorf("JOB_MAX_ATTEMPTS must be between 1 and 10")
	}
	delay, err := envDuration("WORKER_PROCESSING_DELAY", 0)
	if err != nil || delay < 0 {
		return Config{}, fmt.Errorf("WORKER_PROCESSING_DELAY must be a non-negative duration")
	}
	ackWait, err := envDuration("NATS_ACK_WAIT", 2*time.Minute)
	if err != nil || ackWait <= 0 {
		return Config{}, fmt.Errorf("NATS_ACK_WAIT must be a positive duration")
	}
	leaseDuration, err := envDuration("WORKER_LEASE_DURATION", 90*time.Second)
	if err != nil || leaseDuration <= 0 {
		return Config{}, fmt.Errorf("WORKER_LEASE_DURATION must be a positive duration")
	}
	heartbeatInterval, err := envDuration("WORKER_HEARTBEAT_INTERVAL", 30*time.Second)
	if err != nil || heartbeatInterval <= 0 {
		return Config{}, fmt.Errorf("WORKER_HEARTBEAT_INTERVAL must be a positive duration")
	}
	jobTimeout, err := envDuration("WORKER_JOB_TIMEOUT", 10*time.Minute)
	if err != nil || jobTimeout <= 0 {
		return Config{}, fmt.Errorf("WORKER_JOB_TIMEOUT must be a positive duration")
	}
	retryBase, err := envDuration("WORKER_RETRY_BASE_DELAY", 2*time.Second)
	if err != nil || retryBase <= 0 {
		return Config{}, fmt.Errorf("WORKER_RETRY_BASE_DELAY must be a positive duration")
	}
	retryMax, err := envDuration("WORKER_RETRY_MAX_DELAY", 30*time.Second)
	if err != nil || retryMax <= 0 || retryMax < retryBase {
		return Config{}, fmt.Errorf("WORKER_RETRY_MAX_DELAY must be >= WORKER_RETRY_BASE_DELAY")
	}
	if heartbeatInterval >= leaseDuration {
		return Config{}, fmt.Errorf("WORKER_HEARTBEAT_INTERVAL must be shorter than WORKER_LEASE_DURATION")
	}
	if leaseDuration >= ackWait {
		return Config{}, fmt.Errorf("WORKER_LEASE_DURATION must be shorter than NATS_ACK_WAIT")
	}

	c := Config{
		AppEnv: env("APP_ENV", "development"), HTTPAddr: env("HTTP_ADDR", ":8080"),
		DatabaseURL: os.Getenv("DATABASE_URL"), NATSURL: env("NATS_URL", "nats://nats:4222"),
		NATSStream: env("NATS_STREAM", "JOBS"), NATSSubject: env("NATS_SUBJECT", "jobs.created"), NATSAckWait: ackWait,
		MinIOEndpoint: os.Getenv("MINIO_ENDPOINT"), MinIOAccessKey: os.Getenv("MINIO_ACCESS_KEY"),
		MinIOSecretKey: os.Getenv("MINIO_SECRET_KEY"), MinIOBucket: env("MINIO_BUCKET", "okf"),
		MinIOUseSSL: strings.EqualFold(env("MINIO_USE_SSL", "false"), "true"), JWTSecret: os.Getenv("JWT_SECRET"),
		MaxUploadBytes: maxBytes, JobMaxAttempts: maxAttempts, WorkerProcessingDelay: delay,
		WorkerLeaseDuration: leaseDuration, WorkerHeartbeatInterval: heartbeatInterval, WorkerJobTimeout: jobTimeout,
		WorkerRetryBaseDelay: retryBase, WorkerRetryMaxDelay: retryMax,
		DemoForceInvalidBundle: strings.EqualFold(env("DEMO_FORCE_INVALID_BUNDLE", "false"), "true"),
	}
	if c.DatabaseURL == "" || c.MinIOEndpoint == "" || c.MinIOAccessKey == "" || c.MinIOSecretKey == "" {
		return Config{}, fmt.Errorf("DATABASE_URL and MINIO settings are required")
	}
	if len(c.JWTSecret) < 32 {
		return Config{}, fmt.Errorf("JWT_SECRET must contain at least 32 characters")
	}
	if c.AppEnv == "production" && c.DemoForceInvalidBundle {
		return Config{}, fmt.Errorf("DEMO_FORCE_INVALID_BUNDLE cannot be enabled in production")
	}
	return c, nil
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
func envInt(key string, fallback int) (int, error) {
	if os.Getenv(key) == "" {
		return fallback, nil
	}
	return strconv.Atoi(os.Getenv(key))
}
func envInt64(key string, fallback int64) (int64, error) {
	if os.Getenv(key) == "" {
		return fallback, nil
	}
	return strconv.ParseInt(os.Getenv(key), 10, 64)
}
func envDuration(key string, fallback time.Duration) (time.Duration, error) {
	if os.Getenv(key) == "" {
		return fallback, nil
	}
	return time.ParseDuration(os.Getenv(key))
}
