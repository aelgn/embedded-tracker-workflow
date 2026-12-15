// Package server exposes the tracker store and session registry over a JSON
// HTTP API and serves the embedded web UI.
package server

import (
	"embed"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/bysse/embedded-tracker-workflow/internal/sessions"
	"github.com/bysse/embedded-tracker-workflow/internal/store"
	"github.com/bysse/embedded-tracker-workflow/internal/update"
	"github.com/bysse/embedded-tracker-workflow/internal/version"
)

//go:embed ui/*
var uiFS embed.FS

const (
	maxBody           = 1 << 20
	defaultStatsWeeks = 13
)

// Server holds dependencies for the HTTP API handlers and middleware.
type Server struct {
	store       *store.Store
	sessions    *sessions.Registry
	allow       []netip.Prefix
	log         *log.Logger
	updateCheck func() *update.Status
}

// Option configures optional Server behavior.
type Option func(*Server)

// WithUpdateCheck attaches a callback that supplies update status to /healthz.
func WithUpdateCheck(fn func() *update.Status) Option {
	return func(s *Server) {
		s.updateCheck = fn
	}
}

// New constructs an http.Handler for the tracker API and web UI.
//
// TCP requests are checked against the IP allowlist, trusted Host header
// rules, and browser cross-origin protections; requests arriving over a Unix
// domain socket (marked via ConnContext) bypass the IP allowlist and Host
// check and rely on socket filesystem permissions instead.
func New(s *store.Store, allow []netip.Prefix, hosts []string, logger *log.Logger, opts ...Option) http.Handler {
	if logger == nil {
		logger = log.Default()
	}
	srv := &Server{
		store:    s,
		sessions: sessions.New(),
		allow:    allow,
		log:      logger,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(srv)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		resp := struct {
			Status  string         `json:"status"`
			Version string         `json:"version"`
			Update  *update.Status `json:"update,omitempty"`
		}{
			Status:  "ok",
			Version: version.Current().String(),
		}
		if srv.updateCheck != nil {
			resp.Update = srv.updateCheck()
		}
		writeJSON(w, http.StatusOK, resp)
	})

	mux.HandleFunc("GET /projects", srv.listProjects)
	mux.HandleFunc("POST /projects", srv.createProject)
	mux.HandleFunc("GET /projects/{key}", srv.getProject)
	mux.HandleFunc("PATCH /projects/{key}", srv.updateProject)
	mux.HandleFunc("DELETE /projects/{key}", srv.deleteProject)

	mux.HandleFunc("GET /projects/{key}/issues", srv.listIssues)
	mux.HandleFunc("GET /issues", srv.listIssues)
	mux.HandleFunc("POST /projects/{key}/issues", srv.createIssue)
	mux.HandleFunc("POST /projects/{key}/issues/prune", srv.pruneIssues)
	mux.HandleFunc("POST /issues/prune", srv.pruneIssues)

	mux.HandleFunc("GET /projects/{key}/labels", srv.listLabels)
	mux.HandleFunc("GET /labels", srv.listLabels)
	mux.HandleFunc("GET /projects/{key}/stats", srv.stats)
	mux.HandleFunc("GET /stats", srv.stats)

	mux.HandleFunc("GET /issues/{ref}", srv.getIssue)
	mux.HandleFunc("PATCH /issues/{ref}", srv.updateIssue)
	mux.HandleFunc("POST /issues/claim", srv.claimIssues)
	mux.HandleFunc("POST /issues/{ref}/release", srv.releaseIssue)
	mux.HandleFunc("GET /issues/{ref}/comments", srv.listComments)
	mux.HandleFunc("POST /issues/{ref}/comments", srv.addComment)

	mux.HandleFunc("GET /projects/{key}/adrs", srv.listADRs)
	mux.HandleFunc("POST /projects/{key}/adrs", srv.createADR)
	mux.HandleFunc("GET /adrs/{ref}", srv.getADR)
	mux.HandleFunc("PATCH /adrs/{ref}", srv.updateADR)

	mux.HandleFunc("POST /sessions/events", srv.recordSessionEvent)
	mux.HandleFunc("GET /sessions", srv.listSessions)

	mux.HandleFunc("GET /{$}", serveUI)
	mux.Handle("GET /ui/", uiHeaders(http.FileServerFS(uiFS)))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "no such endpoint: "+r.Method+" "+r.URL.Path)
	})

	return srv.logging(srv.allowlist(hostCheck(hosts, crossOrigin(mux))))
}

func serveUI(w http.ResponseWriter, r *http.Request) {
	data, err := uiFS.ReadFile("ui/index.html")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal error")
		return
	}
	setUIHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func uiHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setUIHeaders(w)
		next.ServeHTTP(w, r)
	})
}

func setUIHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap allows http.ResponseController to access the underlying ResponseWriter.
func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func (s *Server) logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.log.Printf("%s %s %d %s", r.Method, r.URL.RequestURI(), rec.status, time.Since(start).Round(time.Microsecond))
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		log.Printf("writing JSON response: %v", err)
	}
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrConflict):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		s.log.Printf("internal error: %v", err)
		writeErr(w, http.StatusInternalServerError, "internal error")
	}
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func isJSON(r *http.Request) bool {
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return mt == "application/json"
}

func listQuery(r *http.Request) (statuses []string, q string) {
	for st := range strings.SplitSeq(r.URL.Query().Get("status"), ",") {
		if st = strings.TrimSpace(st); st != "" {
			statuses = append(statuses, st)
		}
	}
	return statuses, r.URL.Query().Get("q")
}

// --- projects ---

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	ps, err := s.store.ListProjects(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ps)
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	var in store.Project
	if !decode(w, r, &in) {
		return
	}
	p, err := s.store.CreateProject(r.Context(), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) getProject(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.GetProject(r.Context(), r.PathValue("key"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) {
	var in store.ProjectPatch
	if !decode(w, r, &in) {
		return
	}
	p, err := s.store.UpdateProject(r.Context(), r.PathValue("key"), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1"
	if err := s.store.DeleteProject(r.Context(), r.PathValue("key"), force); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- issues ---

func (s *Server) listIssues(w http.ResponseWriter, r *http.Request) {
	statuses, q := listQuery(r)
	f := store.IssueFilter{
		Statuses: statuses,
		Query:    q,
		Label:    r.URL.Query().Get("label"),
		Epic:     r.URL.Query().Get("epic"),
	}
	is, err := s.store.ListIssues(r.Context(), r.PathValue("key"), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, is)
}

func (s *Server) createIssue(w http.ResponseWriter, r *http.Request) {
	var in store.NewIssue
	if !decode(w, r, &in) {
		return
	}
	is, err := s.store.CreateIssueWith(r.Context(), r.PathValue("key"), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, is)
}

func (s *Server) pruneIssues(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Days   *int `json:"days"`
		DryRun bool `json:"dry_run"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Days == nil {
		writeErr(w, http.StatusBadRequest, "days is required")
		return
	}
	is, err := s.store.PruneIssues(r.Context(), r.PathValue("key"), time.Duration(*in.Days)*24*time.Hour, in.DryRun)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, is)
}

func (s *Server) listLabels(w http.ResponseWriter, r *http.Request) {
	ls, err := s.store.ListLabels(r.Context(), r.PathValue("key"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ls)
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	weeks := defaultStatsWeeks
	if raw := r.URL.Query().Get("weeks"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "weeks must be a number")
			return
		}
		weeks = n
	}
	st, err := s.store.Stats(r.Context(), r.PathValue("key"), r.URL.Query().Get("label"), weeks)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) getIssue(w http.ResponseWriter, r *http.Request) {
	is, err := s.store.GetIssue(r.Context(), r.PathValue("ref"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, is)
}

func (s *Server) updateIssue(w http.ResponseWriter, r *http.Request) {
	var in store.IssuePatch
	if !decode(w, r, &in) {
		return
	}
	is, err := s.store.UpdateIssue(r.Context(), r.PathValue("ref"), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, is)
}

func (s *Server) claimIssues(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Refs  []string `json:"refs"`
		Owner string   `json:"owner"`
		TTL   string   `json:"ttl"`
		Renew bool     `json:"renew"`
	}
	if !decode(w, r, &in) {
		return
	}
	var ttl time.Duration
	if in.TTL != "" {
		d, err := time.ParseDuration(in.TTL)
		if err != nil || d <= 0 {
			writeErr(w, http.StatusBadRequest, "invalid ttl: must be a positive duration such as 2h or 30m")
			return
		}
		ttl = d
	}
	is, err := s.store.ClaimIssues(r.Context(), in.Refs, in.Owner, ttl, in.Renew)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, is)
}

func (s *Server) releaseIssue(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Owner  string `json:"owner"`
		Force  bool   `json:"force"`
		Status string `json:"status"`
	}
	if !decode(w, r, &in) {
		return
	}
	is, err := s.store.ReleaseIssue(r.Context(), r.PathValue("ref"), in.Owner, in.Force, in.Status)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, is)
}

// --- comments ---

func (s *Server) listComments(w http.ResponseWriter, r *http.Request) {
	cs, err := s.store.ListComments(r.Context(), r.PathValue("ref"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cs)
}

func (s *Server) addComment(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Author string `json:"author"`
		Body   string `json:"body"`
	}
	if isJSON(r) {
		if !decode(w, r, &in) {
			return
		}
	} else {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			writeErr(w, http.StatusBadRequest, "reading body: "+err.Error())
			return
		}
		in.Body = string(raw)
		in.Author = r.URL.Query().Get("author")
		if in.Author == "" {
			in.Author = r.Header.Get("X-Author")
		}
	}
	c, err := s.store.AddComment(r.Context(), r.PathValue("ref"), in.Author, in.Body)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

// --- ADRs ---

func (s *Server) listADRs(w http.ResponseWriter, r *http.Request) {
	statuses, q := listQuery(r)
	f := store.ADRFilter{Statuses: statuses, Query: q}
	as, err := s.store.ListADRs(r.Context(), r.PathValue("key"), f)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, as)
}

func (s *Server) createADR(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Title  string `json:"title"`
		Body   string `json:"body"`
		Status string `json:"status"`
	}
	if !decode(w, r, &in) {
		return
	}
	a, err := s.store.CreateADR(r.Context(), r.PathValue("key"), in.Title, in.Body, in.Status)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, a)
}

func (s *Server) getADR(w http.ResponseWriter, r *http.Request) {
	a, err := s.store.GetADR(r.Context(), r.PathValue("ref"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) updateADR(w http.ResponseWriter, r *http.Request) {
	var in store.ADRPatch
	if !decode(w, r, &in) {
		return
	}
	a, err := s.store.UpdateADR(r.Context(), r.PathValue("ref"), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}
