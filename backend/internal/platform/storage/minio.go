package storage

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/config"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

type Store struct {
	client *minio.Client
	bucket string
}

func Connect(ctx context.Context, c config.Config) (*Store, error) {
	client, err := minio.New(c.MinIOEndpoint, &minio.Options{Creds: credentials.NewStaticV4(c.MinIOAccessKey, c.MinIOSecretKey, ""), Secure: c.MinIOUseSSL})
	if err != nil {
		return nil, err
	}
	var lastErr error
	for deadline := time.Now().Add(45 * time.Second); ; {
		exists, e := client.BucketExists(ctx, c.MinIOBucket)
		if e == nil {
			if !exists {
				e = client.MakeBucket(ctx, c.MinIOBucket, minio.MakeBucketOptions{})
			}
			if e == nil {
				return &Store{client: client, bucket: c.MinIOBucket}, nil
			}
		}
		lastErr = e
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("connect to object storage: %w", lastErr)
		}
		time.Sleep(time.Second)
	}
}
func (s *Store) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) (minio.UploadInfo, error) {
	return s.client.PutObject(ctx, s.bucket, key, body, size, minio.PutObjectOptions{ContentType: contentType})
}
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, minio.ObjectInfo, error) {
	obj, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, minio.ObjectInfo{}, err
	}
	info, err := obj.Stat()
	if err != nil {
		obj.Close()
		return nil, minio.ObjectInfo{}, err
	}
	return obj, info, nil
}
func (s *Store) Remove(ctx context.Context, key string) error {
	return s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{})
}
