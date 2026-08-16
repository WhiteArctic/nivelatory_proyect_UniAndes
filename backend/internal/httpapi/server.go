package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/auth"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/config"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/domain"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/platform/queue"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/platform/storage"
	"github.com/WhiteArctic/nivelatory_proyect_UniAndes/backend/internal/repository"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

type Server struct {
	config  config.Config
	repo    *repository.Repository
	objects *storage.Store
	queue   *queue.Queue
	log     *slog.Logger
}
type contextKey string

const userIDKey contextKey = "user_id"

func New(c config.Config, r *repository.Repository, o *storage.Store, q *queue.Queue, log *slog.Logger) *Server {
	return &Server{config: c, repo: r, objects: o, queue: q, log: log}
}

func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(s.requestID, s.securityHeaders, s.recoverer, s.logRequest)
	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Route("/api/v1", func(r chi.Router) {
		r.Post("/auth/register", s.register)
		r.Post("/auth/login", s.login)
		r.Post("/auth/logout", s.logout)
		r.Group(func(r chi.Router) {
			r.Use(s.requireAuth)
			r.Get("/me", s.me)
			r.Post("/documents", s.upload)
			r.Get("/jobs", s.listJobs)
			r.Get("/jobs/{jobID}", s.getJob)
			r.Get("/jobs/{jobID}/download", s.downloadBundle)
			r.Post("/demo/jobs/{jobID}/redeliver", s.redeliverForDemo)
		})
	})
	return r
}
func (s *Server) requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-ID", uuid.NewString())
		next.ServeHTTP(w, r)
	})
}
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}
func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic", "value", rec)
				writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
func (s *Server) logRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		s.log.Info("request", "method", r.Method, "path", r.URL.Path, "duration", time.Since(start).String())
	})
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := ""
		if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
			token = strings.TrimPrefix(h, "Bearer ")
		} else if c, err := r.Cookie(auth.CookieName()); err == nil {
			token = c.Value
		}
		if token == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized", "authentication is required")
			return
		}
		id, err := auth.ParseToken(token, s.config.JWTSecret)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid or expired session")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userIDKey, id)))
	})
}
func userID(r *http.Request) uuid.UUID { return r.Context().Value(userIDKey).(uuid.UUID) }

type credentials struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	in.Email = normalizeEmail(in.Email)
	if !validEmail(in.Email) {
		writeError(w, 400, "invalid_email", "provide a valid email address")
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		writeError(w, 400, "invalid_password", err.Error())
		return
	}
	u := domain.User{ID: uuid.New(), Email: in.Email, PasswordHash: hash}
	if err = s.repo.CreateUser(r.Context(), u); err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			writeError(w, 409, "email_exists", "an account with this email already exists")
			return
		}
		s.internalError(w, err)
		return
	}
	s.issueSession(w, u.ID)
	writeJSON(w, 201, map[string]any{"user": map[string]string{"id": u.ID.String(), "email": u.Email}})
}
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in credentials
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	u, err := s.repo.FindUserByEmail(r.Context(), normalizeEmail(in.Email))
	if err != nil || !auth.VerifyPassword(u.PasswordHash, in.Password) {
		writeError(w, 401, "invalid_credentials", "email or password is incorrect")
		return
	}
	s.issueSession(w, u.ID)
	writeJSON(w, 200, map[string]any{"user": map[string]string{"id": u.ID.String(), "email": u.Email}})
}
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: auth.CookieName(), Value: "", Path: "/api/v1", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) issueSession(w http.ResponseWriter, id uuid.UUID) {
	token, err := auth.NewToken(id, s.config.JWTSecret)
	if err != nil {
		panic(err)
	}
	http.SetCookie(w, &http.Cookie{Name: auth.CookieName(), Value: token, Path: "/api/v1", HttpOnly: true, Secure: s.config.AppEnv == "production", SameSite: http.SameSiteLaxMode, MaxAge: int((8 * time.Hour).Seconds())})
}
func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	u, err := s.repo.FindUserByID(r.Context(), userID(r))
	if err != nil {
		s.internalError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"user": map[string]string{"id": u.ID.String(), "email": u.Email}})
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		writeError(w, 415, "unsupported_media_type", "use multipart/form-data with a file field")
		return
	}
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, 400, "invalid_multipart", "invalid multipart body")
		return
	}
	var partFound bool
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeError(w, 400, "invalid_multipart", "could not read upload")
			return
		}
		if part.FormName() != "file" || part.FileName() == "" {
			part.Close()
			continue
		}
		if partFound {
			part.Close()
			writeError(w, 400, "multiple_files", "send exactly one file")
			return
		}
		partFound = true
		filename := safeFilename(part.FileName())
		if filename == "" {
			part.Close()
			writeError(w, 400, "invalid_filename", "file name is not allowed")
			return
		}
		ext := strings.ToLower(filepath.Ext(filename))
		if ext != ".md" && ext != ".txt" {
			part.Close()
			writeError(w, 415, "unsupported_format", "only .md and .txt are supported in the base version")
			return
		}
		docID, jobID := uuid.New(), uuid.New()
		key := fmt.Sprintf("originals/%s/%s/%s", userID(r), docID, filename)
		hash := sha256.New()
		limited := io.LimitReader(part, s.config.MaxUploadBytes+1)
		info, err := s.objects.Put(r.Context(), key, io.TeeReader(limited, hash), -1, contentTypeFor(ext))
		part.Close()
		if err != nil {
			s.objects.Remove(r.Context(), key)
			s.internalError(w, fmt.Errorf("store original: %w", err))
			return
		}
		if info.Size <= 0 || info.Size > s.config.MaxUploadBytes {
			s.objects.Remove(r.Context(), key)
			writeError(w, 413, "file_too_large", fmt.Sprintf("file must be between 1 byte and %d bytes", s.config.MaxUploadBytes))
			return
		}
		doc := domain.Document{ID: docID, OwnerID: userID(r), ObjectKey: key, OriginalFilename: filename, MediaType: contentTypeFor(ext), SizeBytes: info.Size, SHA256: hex.EncodeToString(hash.Sum(nil))}
		job := domain.Job{ID: jobID, OwnerID: userID(r), DocumentID: docID, MaxAttempts: s.config.JobMaxAttempts}
		err = s.repo.CreateDocumentJobAndOutbox(r.Context(), doc, job, domain.JobMessage{JobID: jobID}, s.config.NATSSubject)
		if err != nil {
			s.objects.Remove(r.Context(), key)
			s.internalError(w, fmt.Errorf("create job: %w", err))
			return
		}
		// Fast-path dispatch. If NATS is unavailable, the persisted outbox is retried by the dispatcher.
		if err := s.DispatchPending(r.Context()); err != nil {
			s.log.Warn("outbox dispatch deferred", "error", err)
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"job_id": jobID, "status": "queued"})
		return
	}
	if !partFound {
		writeError(w, 400, "missing_file", "multipart field file is required")
	}
}
func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.repo.ListJobsForOwner(r.Context(), userID(r), 50)
	if err != nil {
		s.internalError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"jobs": jobs})
}
func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r)
	if !ok {
		return
	}
	job, err := s.repo.GetJobForOwner(r.Context(), id, userID(r))
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, 404, "not_found", "job not found")
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"job": job})
}
func (s *Server) downloadBundle(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r)
	if !ok {
		return
	}
	job, err := s.repo.GetJobForOwner(r.Context(), id, userID(r))
	if errors.Is(err, repository.ErrNotFound) || job.Status != "succeeded" || job.Bundle == nil {
		writeError(w, 404, "not_found", "bundle not found")
		return
	}
	if err != nil {
		s.internalError(w, err)
		return
	}
	body, info, err := s.objects.Get(r.Context(), job.Bundle.ObjectKey)
	if err != nil {
		s.internalError(w, fmt.Errorf("read bundle: %w", err))
		return
	}
	defer body.Close()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"okf-bundle-%s.zip\"", id))
	if _, err = io.Copy(w, body); err != nil {
		s.log.Warn("download interrupted", "job_id", id, "error", err)
	}
}
func (s *Server) redeliverForDemo(w http.ResponseWriter, r *http.Request) {
	if s.config.AppEnv == "production" {
		writeError(w, 404, "not_found", "not found")
		return
	}
	id, ok := pathUUID(w, r)
	if !ok {
		return
	}
	if _, err := s.repo.GetJobForOwner(r.Context(), id, userID(r)); errors.Is(err, repository.ErrNotFound) {
		writeError(w, 404, "not_found", "job not found")
		return
	} else if err != nil {
		s.internalError(w, err)
		return
	}
	payload, err := json.Marshal(domain.JobMessage{JobID: id})
	if err != nil {
		s.internalError(w, err)
		return
	}
	if err = s.queue.Publish(r.Context(), s.config.NATSSubject, payload); err != nil {
		s.internalError(w, err)
		return
	}
	writeJSON(w, 202, map[string]string{"status": "redelivered"})
}

func (s *Server) DispatchPending(ctx context.Context) error {
	events, err := s.repo.FetchPendingOutbox(ctx, 20)
	if err != nil {
		return err
	}
	for _, e := range events {
		publishCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = s.queue.Publish(publishCtx, e.Topic, e.Payload)
		cancel()
		if err != nil {
			_ = s.repo.MarkOutboxError(ctx, e.ID, err)
			return err
		}
		if err = s.repo.MarkOutboxPublished(ctx, e.ID); err != nil {
			return err
		}
	}
	return nil
}
func (s *Server) StartOutboxDispatcher(ctx context.Context) {
	go func() {
		tick := time.NewTicker(3 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if err := s.DispatchPending(ctx); err != nil {
					s.log.Warn("outbox dispatch", "error", err)
				}
			}
		}
	}()
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(r.Body, 16*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return errors.New("malformed JSON body")
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("JSON body must contain one object")
	}
	return nil
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}
func (s *Server) internalError(w http.ResponseWriter, err error) {
	s.log.Error("request failed", "error", err)
	writeError(w, 500, "internal_error", "internal server error")
}
func pathUUID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "jobID"))
	if err != nil {
		writeError(w, 400, "invalid_job_id", "job id must be a UUID")
		return uuid.Nil, false
	}
	return id, true
}
func normalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

var emailPattern = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

func validEmail(email string) bool { return len(email) <= 254 && emailPattern.MatchString(email) }
func safeFilename(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "." || name == "" || strings.Contains(name, "..") || len(name) > 120 {
		return ""
	}
	name = strings.Map(func(r rune) rune {
		if r < ' ' || r == '/' || r == '\\' || r == ':' {
			return -1
		}
		return r
	}, name)
	return name
}
func contentTypeFor(ext string) string {
	if ext == ".md" {
		return "text/markdown; charset=utf-8"
	}
	return mime.TypeByExtension(".txt")
}
