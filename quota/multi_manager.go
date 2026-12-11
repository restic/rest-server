package quota

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
)

// SubjectQuota tracks usage and limits for one subject (user or repo).
type SubjectQuota struct {
	Limit int64
	used  int64 // accessed atomically
}

func (sq SubjectQuota) Used() int64 {
	return atomic.LoadInt64(&sq.used)
}

func (sq *SubjectQuota) inc(by int64) {
	atomic.AddInt64(&sq.used, by)
}

// MultiManager extends the existing quota system with per-user and per-repo limits.
// A nil *MultiManager is valid and disables all per-subject quota checks.
type MultiManager struct {
	mu sync.RWMutex

	// Per-subject tracking; lazily created on first write.
	userQuotas map[string]*SubjectQuota // key: username
	repoQuotas map[string]*SubjectQuota // key: repo path ("alice/laptop")

	// Defaults applied when no specific entry exists (0 = no default limit).
	defaultUserLimit int64
	defaultRepoLimit int64

	// Filesystem root for tallying existing usage at startup.
	basePath string

	// Path to config file for hot-reloads on SIGHUP.
	configPath string

	// MetricsHook is called after each IncUsage call with a snapshot of all
	// current user and repo stats. It is safe to set before the first
	// concurrent use. If nil, no metrics are updated.
	MetricsHook func(userStats, repoStats map[string]SubjectQuota)
}

// NewMultiManager creates a MultiManager by reading the quota config file and
// tallying the existing on-disk usage under basePath.
func NewMultiManager(basePath, configPath string) (*MultiManager, error) {
	cfg, err := ParseQuotaFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("loading quota config: %w", err)
	}

	mm := &MultiManager{
		userQuotas:       make(map[string]*SubjectQuota),
		repoQuotas:       make(map[string]*SubjectQuota),
		defaultUserLimit: cfg.DefaultUserLimit,
		defaultRepoLimit: cfg.DefaultRepoLimit,
		basePath:         basePath,
		configPath:       configPath,
	}

	// Seed limits from the config file.
	for user, limit := range cfg.UserLimits {
		mm.userQuotas[user] = &SubjectQuota{Limit: limit}
	}
	for repo, limit := range cfg.RepoLimits {
		mm.repoQuotas[repo] = &SubjectQuota{Limit: limit}
	}

	// Tally existing usage.
	if err := mm.tallyUsage(); err != nil {
		log.Printf("WARNING: quota usage tally failed: %v", err)
	}

	go mm.watchForReload()

	return mm, nil
}

// tallyUsage walks basePath once and attributes each file's size to its user
// and repo based on the directory structure:
//
//	<basePath>/<user>/<repo>/<objectType>/...   (two-level)
//	<basePath>/<user>/<objectType>/...           (one-level, user == repo path)
func (mm *MultiManager) tallyUsage() error {
	entries, err := os.ReadDir(mm.basePath)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		username := entry.Name()
		userPath := filepath.Join(mm.basePath, username)

		// Does this directory itself look like a repo?
		if isRepoDir(userPath) {
			size, err := tallySize(userPath)
			if err != nil {
				log.Printf("WARNING: quota tally for %q failed: %v", userPath, err)
				continue
			}
			mm.incUsageLocked(username, username, size)
			continue
		}

		// Otherwise look one level deeper for sub-repos.
		subEntries, err := os.ReadDir(userPath)
		if err != nil {
			log.Printf("WARNING: quota tally ReadDir %q failed: %v", userPath, err)
			continue
		}
		for _, sub := range subEntries {
			if !sub.IsDir() {
				continue
			}
			repoName := sub.Name()
			repoPath := filepath.Join(userPath, repoName)
			if !isRepoDir(repoPath) {
				continue
			}
			size, err := tallySize(repoPath)
			if err != nil {
				log.Printf("WARNING: quota tally for %q failed: %v", repoPath, err)
				continue
			}
			repoKey := username + "/" + repoName
			mm.incUsageLocked(username, repoKey, size)
		}
	}
	return nil
}

// isRepoDir reports whether a directory looks like a restic repository.
func isRepoDir(path string) bool {
	for _, subdir := range []string{"data", "index", "keys", "locks", "snapshots"} {
		info, err := os.Stat(filepath.Join(path, subdir))
		if err == nil && info.IsDir() {
			return true
		}
	}
	return false
}

// incUsageLocked adds size to both the user and repo usage counters.
// Must be called with no lock held (acquires write lock internally).
func (mm *MultiManager) incUsageLocked(username, repoPath string, size int64) {
	mm.mu.Lock()
	defer mm.mu.Unlock()

	userQ := mm.getOrCreateUserQuota(username)
	userQ.inc(size)

	repoQ := mm.getOrCreateRepoQuota(repoPath)
	repoQ.inc(size)
}

// getOrCreateUserQuota returns the SubjectQuota for username, creating it if necessary.
// Caller must hold mm.mu (at least for writing).
func (mm *MultiManager) getOrCreateUserQuota(username string) *SubjectQuota {
	if q, ok := mm.userQuotas[username]; ok {
		return q
	}
	q := &SubjectQuota{Limit: mm.defaultUserLimit}
	mm.userQuotas[username] = q
	return q
}

// getOrCreateRepoQuota returns the SubjectQuota for repoPath, creating it if necessary.
// Caller must hold mm.mu (at least for writing).
func (mm *MultiManager) getOrCreateRepoQuota(repoPath string) *SubjectQuota {
	if q, ok := mm.repoQuotas[repoPath]; ok {
		return q
	}
	q := &SubjectQuota{Limit: mm.defaultRepoLimit}
	mm.repoQuotas[repoPath] = q
	return q
}

// getUserLimit returns the effective per-user limit for username.
// Caller must hold mm.mu (at least for reading).
func (mm *MultiManager) getUserLimit(username string) int64 {
	if q, ok := mm.userQuotas[username]; ok {
		return q.Limit
	}
	return mm.defaultUserLimit
}

// getRepoLimit returns the effective per-repo limit for repoPath.
// Caller must hold mm.mu (at least for reading).
func (mm *MultiManager) getRepoLimit(repoPath string) int64 {
	if q, ok := mm.repoQuotas[repoPath]; ok {
		return q.Limit
	}
	return mm.defaultRepoLimit
}

// getUserUsed returns the current usage for username.
// Caller must hold mm.mu (at least for reading).
func (mm *MultiManager) getUserUsed(username string) int64 {
	if q, ok := mm.userQuotas[username]; ok {
		return q.Used()
	}
	return 0
}

// getRepoUsed returns the current usage for repoPath.
// Caller must hold mm.mu (at least for reading).
func (mm *MultiManager) getRepoUsed(repoPath string) int64 {
	if q, ok := mm.repoQuotas[repoPath]; ok {
		return q.Used()
	}
	return 0
}

// AllowWrite checks whether a write of contentLength bytes is permitted for
// the given user and repo. contentLength <= 0 means unknown/not checked here
// (the streaming writer wrapper will then enforce it).
// Returns (true, 0) when the write is allowed, or (false, httpStatusCode) otherwise.
// A nil receiver always allows writes.
func (mm *MultiManager) AllowWrite(username, repoPath string, contentLength int64) (bool, int) {
	if mm == nil || contentLength <= 0 {
		return true, 0
	}

	mm.mu.RLock()
	defer mm.mu.RUnlock()

	// Check per-repo limit.
	if limit := mm.getRepoLimit(repoPath); limit > 0 {
		if mm.getRepoUsed(repoPath)+contentLength > limit {
			return false, http.StatusInsufficientStorage
		}
	}

	// Check per-user limit.
	if limit := mm.getUserLimit(username); limit > 0 {
		if mm.getUserUsed(username)+contentLength > limit {
			return false, http.StatusInsufficientStorage
		}
	}

	return true, 0
}

// IncUsage atomically adjusts the per-user and per-repo usage counters by by bytes.
// Negative values are used to account for deletions.
// A nil receiver is a no-op.
func (mm *MultiManager) IncUsage(username, repoPath string, by int64) {
	if mm == nil {
		return
	}

	mm.mu.Lock()
	mm.getOrCreateUserQuota(username).inc(by)
	mm.getOrCreateRepoQuota(repoPath).inc(by)
	hook := mm.MetricsHook
	mm.mu.Unlock()

	if hook != nil {
		hook(mm.UserStats(), mm.RepoStats())
	}
}

// WrapWriter returns a writer that enforces per-user and per-repo quota limits
// for streaming writes. Unlike AllowWrite, it is invoked for each Write() call,
// so it catches writes whose size was not declared in Content-Length.
// A nil receiver returns the original writer unchanged.
func (mm *MultiManager) WrapWriter(w io.Writer, username, repoPath string) io.Writer {
	if mm == nil {
		return w
	}
	return &multiQuotaWriter{Writer: w, mm: mm, username: username, repoPath: repoPath}
}

// multiQuotaWriter enforces per-user and per-repo quota limits during streaming writes.
type multiQuotaWriter struct {
	io.Writer
	mm       *MultiManager
	username string
	repoPath string
}

func (w *multiQuotaWriter) Write(p []byte) (int, error) {
	size := int64(len(p))

	w.mm.mu.RLock()
	repoLimit := w.mm.getRepoLimit(w.repoPath)
	repoUsed := w.mm.getRepoUsed(w.repoPath)
	userLimit := w.mm.getUserLimit(w.username)
	userUsed := w.mm.getUserUsed(w.username)
	w.mm.mu.RUnlock()

	if repoLimit > 0 && repoUsed+size > repoLimit {
		return 0, fmt.Errorf("repo %q has reached its quota (%d bytes)", w.repoPath, repoLimit)
	}
	if userLimit > 0 && userUsed+size > userLimit {
		return 0, fmt.Errorf("user %q has reached their quota (%d bytes)", w.username, userLimit)
	}

	n, err := w.Writer.Write(p)
	if n > 0 {
		w.mm.IncUsage(w.username, w.repoPath, int64(n))
	}
	return n, err
}

// Reload re-reads the quota config file and updates limits without resetting usage counters.
// A nil receiver is a no-op and returns nil.
func (mm *MultiManager) Reload() error {
	if mm == nil {
		return nil
	}

	cfg, err := ParseQuotaFile(mm.configPath)
	if err != nil {
		return err
	}

	mm.mu.Lock()
	defer mm.mu.Unlock()

	mm.defaultUserLimit = cfg.DefaultUserLimit
	mm.defaultRepoLimit = cfg.DefaultRepoLimit

	for user, limit := range cfg.UserLimits {
		if q, ok := mm.userQuotas[user]; ok {
			q.Limit = limit
		} else {
			mm.userQuotas[user] = &SubjectQuota{Limit: limit}
		}
	}

	for repo, limit := range cfg.RepoLimits {
		if q, ok := mm.repoQuotas[repo]; ok {
			q.Limit = limit
		} else {
			mm.repoQuotas[repo] = &SubjectQuota{Limit: limit}
		}
	}

	log.Printf("Quota configuration reloaded from %s", mm.configPath)
	return nil
}

// watchForReload waits for SIGHUP and calls Reload().
func (mm *MultiManager) watchForReload() {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGHUP)
	for range c {
		if err := mm.Reload(); err != nil {
			log.Printf("ERROR reloading quota config: %v", err)
		}
	}
}

// UserStats returns a snapshot of usage and limit for all tracked users.
// The returned map is safe to read; it is a copy.
func (mm *MultiManager) UserStats() map[string]SubjectQuota {
	if mm == nil {
		return nil
	}
	mm.mu.RLock()
	defer mm.mu.RUnlock()

	out := make(map[string]SubjectQuota, len(mm.userQuotas))
	for k, v := range mm.userQuotas {
		out[k] = SubjectQuota{Limit: v.Limit, used: v.Used()}
	}
	return out
}

// RepoStats returns a snapshot of usage and limit for all tracked repos.
func (mm *MultiManager) RepoStats() map[string]SubjectQuota {
	if mm == nil {
		return nil
	}
	mm.mu.RLock()
	defer mm.mu.RUnlock()

	out := make(map[string]SubjectQuota, len(mm.repoQuotas))
	for k, v := range mm.repoQuotas {
		out[k] = SubjectQuota{Limit: v.Limit, used: v.Used()}
	}
	return out
}
