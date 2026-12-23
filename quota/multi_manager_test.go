package quota

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// newTestMultiManager creates a MultiManager from a quota file string and an
// empty base directory (no files on disk, so usage starts at zero).
func newTestMultiManager(t *testing.T, quotaContent string) *MultiManager {
	t.Helper()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "quota.conf")
	if err := os.WriteFile(cfgPath, []byte(quotaContent), 0600); err != nil {
		t.Fatal(err)
	}
	mm, err := NewMultiManager(dir, cfgPath)
	if err != nil {
		t.Fatalf("NewMultiManager: %v", err)
	}
	return mm
}

func TestMultiManager_NilReceiverAllowsAll(t *testing.T) {
	var mm *MultiManager
	ok, code := mm.AllowWrite("alice", "alice/laptop", 100)
	if !ok || code != 0 {
		t.Errorf("nil receiver should allow all writes")
	}
}

func TestMultiManager_NoLimits(t *testing.T) {
	mm := newTestMultiManager(t, "# no limits\n")
	ok, _ := mm.AllowWrite("alice", "alice/laptop", 1<<30)
	if !ok {
		t.Error("expected write to be allowed when no limits are configured")
	}
}

func TestMultiManager_UserLimitEnforced(t *testing.T) {
	mm := newTestMultiManager(t, "user:alice 100\n")

	// First write — within limit.
	ok, _ := mm.AllowWrite("alice", "alice/laptop", 50)
	if !ok {
		t.Fatal("expected first write to be allowed")
	}
	mm.IncUsage("alice", "alice/laptop", 50)

	// Second write — would exceed user limit.
	ok, code := mm.AllowWrite("alice", "alice/laptop", 60)
	if ok {
		t.Error("expected second write to be rejected")
	}
	if code != 507 {
		t.Errorf("expected status 507, got %d", code)
	}
}

func TestMultiManager_RepoLimitEnforced(t *testing.T) {
	mm := newTestMultiManager(t, "repo:alice/laptop 100\n")

	ok, _ := mm.AllowWrite("alice", "alice/laptop", 80)
	if !ok {
		t.Fatal("expected first write allowed")
	}
	mm.IncUsage("alice", "alice/laptop", 80)

	ok, code := mm.AllowWrite("alice", "alice/laptop", 30)
	if ok {
		t.Error("expected write rejected when repo limit exceeded")
	}
	if code != 507 {
		t.Errorf("expected 507, got %d", code)
	}
}

func TestMultiManager_DefaultUserLimit(t *testing.T) {
	mm := newTestMultiManager(t, "default:user 200\n")

	// Unknown user "bob" gets default limit.
	mm.IncUsage("bob", "bob", 190)
	ok, code := mm.AllowWrite("bob", "bob", 20)
	if ok {
		t.Error("expected rejection for user exceeding default limit")
	}
	if code != 507 {
		t.Errorf("expected 507, got %d", code)
	}
}

func TestMultiManager_DefaultRepoLimit(t *testing.T) {
	mm := newTestMultiManager(t, "default:repo 200\n")

	mm.IncUsage("alice", "alice/photos", 190)
	ok, code := mm.AllowWrite("alice", "alice/photos", 20)
	if ok {
		t.Error("expected rejection for repo exceeding default limit")
	}
	if code != 507 {
		t.Errorf("expected 507, got %d", code)
	}
}

func TestMultiManager_UserPassesButRepoBlocks(t *testing.T) {
	mm := newTestMultiManager(t, "user:alice 1000\nrepo:alice/laptop 100\n")

	// User has 1000, repo has 100. Use 90 bytes.
	mm.IncUsage("alice", "alice/laptop", 90)

	// Try writing 20 more — user allows (90+20=110 < 1000) but repo blocks (90+20=110 > 100).
	ok, _ := mm.AllowWrite("alice", "alice/laptop", 20)
	if ok {
		t.Error("expected write blocked by repo limit even though user limit passes")
	}
}

func TestMultiManager_ZeroLengthAlwaysAllowed(t *testing.T) {
	mm := newTestMultiManager(t, "user:alice 1\nrepo:alice/repo 1\n")
	// Even if limits are exceeded, a zero-length write is allowed.
	mm.IncUsage("alice", "alice/repo", 999)
	ok, _ := mm.AllowWrite("alice", "alice/repo", 0)
	if !ok {
		t.Error("zero-length write should always be allowed")
	}
}

func TestMultiManager_NegativeContentLengthAllows(t *testing.T) {
	mm := newTestMultiManager(t, "user:alice 1\n")
	mm.IncUsage("alice", "alice/repo", 999)
	ok, _ := mm.AllowWrite("alice", "alice/repo", -1)
	if !ok {
		t.Error("negative content length should pass the pre-check (streaming wrapper handles it)")
	}
}

func TestMultiManager_IncUsageDecrements(t *testing.T) {
	mm := newTestMultiManager(t, "user:alice 100\n")
	mm.IncUsage("alice", "alice/repo", 80)
	mm.IncUsage("alice", "alice/repo", -80) // deletion

	ok, _ := mm.AllowWrite("alice", "alice/repo", 90)
	if !ok {
		t.Error("expected write allowed after decrement brought usage back down")
	}
}

func TestMultiManager_WrapWriter_EnforcesRepoLimit(t *testing.T) {
	mm := newTestMultiManager(t, "repo:alice/laptop 100\n")

	var buf bytes.Buffer
	w := mm.WrapWriter(&buf, "alice", "alice/laptop")

	// Write 80 bytes — fine.
	data := bytes.Repeat([]byte("x"), 80)
	n, err := w.Write(data)
	if err != nil || n != 80 {
		t.Fatalf("unexpected: n=%d err=%v", n, err)
	}

	// Write 30 more — should exceed repo limit of 100.
	_, err = w.Write(bytes.Repeat([]byte("y"), 30))
	if err == nil {
		t.Error("expected error when exceeding repo limit via WrapWriter")
	}
}

func TestMultiManager_WrapWriter_EnforcesUserLimit(t *testing.T) {
	mm := newTestMultiManager(t, "user:alice 100\n")

	var buf bytes.Buffer
	w := mm.WrapWriter(&buf, "alice", "alice/laptop")

	_, err := w.Write(bytes.Repeat([]byte("x"), 80))
	if err != nil {
		t.Fatal(err)
	}

	_, err = w.Write(bytes.Repeat([]byte("y"), 30))
	if err == nil {
		t.Error("expected error when exceeding user limit via WrapWriter")
	}
}

func TestMultiManager_WrapWriter_NilPassThrough(t *testing.T) {
	var mm *MultiManager
	var buf bytes.Buffer
	w := mm.WrapWriter(&buf, "alice", "alice/repo")
	_, err := io.WriteString(w, "hello")
	if err != nil {
		t.Fatal(err)
	}
	if buf.String() != "hello" {
		t.Errorf("unexpected output: %q", buf.String())
	}
}

func TestMultiManager_Reload(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "quota.conf")

	// Write initial config with a small user limit.
	if err := os.WriteFile(cfgPath, []byte("user:alice 100\n"), 0600); err != nil {
		t.Fatal(err)
	}
	mm, err := NewMultiManager(dir, cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	// Use 90 bytes.
	mm.IncUsage("alice", "alice/repo", 90)

	// Reload with an increased limit.
	if err := os.WriteFile(cfgPath, []byte("user:alice 500\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := mm.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}

	// 90 + 20 = 110 which is now within the new 500 limit.
	ok, _ := mm.AllowWrite("alice", "alice/repo", 20)
	if !ok {
		t.Error("expected write allowed after limit increase via Reload")
	}
}

func TestMultiManager_TallyUsageOnInit(t *testing.T) {
	dir := t.TempDir()

	// Create a fake repo structure for user "alice", sub-repo "laptop".
	repoPath := filepath.Join(dir, "alice", "laptop")
	for _, subdir := range []string{"data", "index", "keys", "locks", "snapshots"} {
		if err := os.MkdirAll(filepath.Join(repoPath, subdir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Write a 500-byte file inside the repo's data dir.
	const fileSize = 500
	if err := os.WriteFile(filepath.Join(repoPath, "data", "blob"), bytes.Repeat([]byte("a"), fileSize), 0600); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(dir, "quota.conf")
	// Set a generous limit first so we can read back the actual tallied usage.
	if err := os.WriteFile(cfgPath, []byte("user:alice 10000000\nrepo:alice/laptop 10000000\n"), 0600); err != nil {
		t.Fatal(err)
	}

	mm, err := NewMultiManager(dir, cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	// Verify that tally ran and counted at least the 500-byte file.
	repoStats := mm.RepoStats()
	repoUsed := repoStats["alice/laptop"].Used()
	if repoUsed < fileSize {
		t.Fatalf("expected tallied usage >= %d bytes, got %d", fileSize, repoUsed)
	}

	// Re-create manager with a limit just barely above the current usage,
	// then a limit just below current usage + a write, to verify enforcement.
	const headroom = 100
	tightLimit := repoUsed + headroom
	if err := os.WriteFile(cfgPath, []byte(fmt.Sprintf("user:alice %d\nrepo:alice/laptop %d\n",
		tightLimit+5000, tightLimit)), 0600); err != nil {
		t.Fatal(err)
	}
	mm2, err := NewMultiManager(dir, cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	// Small write within headroom — allowed.
	ok, _ := mm2.AllowWrite("alice", "alice/laptop", headroom/2)
	if !ok {
		t.Error("expected small write to be allowed: within headroom")
	}

	// Large write exceeding headroom — rejected.
	ok, code := mm2.AllowWrite("alice", "alice/laptop", headroom+1)
	if ok {
		t.Error("expected rejection: write would exceed tight repo limit")
	}
	if code != 507 {
		t.Errorf("expected 507, got %d", code)
	}
}

func TestMultiManager_Stats(t *testing.T) {
	mm := newTestMultiManager(t, "user:alice 100\nrepo:alice/repo 50\n")
	mm.IncUsage("alice", "alice/repo", 30)

	userStats := mm.UserStats()
	if q, ok := userStats["alice"]; !ok {
		t.Error("alice not in UserStats")
	} else if q.Used() != 30 {
		t.Errorf("UserStats alice used = %d, want 30", q.Used())
	}

	repoStats := mm.RepoStats()
	if q, ok := repoStats["alice/repo"]; !ok {
		t.Error("alice/repo not in RepoStats")
	} else if q.Used() != 30 {
		t.Errorf("RepoStats alice/repo used = %d, want 30", q.Used())
	}
}

func TestMultiManager_MultipleReposSameUser(t *testing.T) {
	mm := newTestMultiManager(t, "user:alice 200\nrepo:alice/laptop 100\nrepo:alice/desktop 100\n")

	// Use 80 bytes in each repo.
	mm.IncUsage("alice", "alice/laptop", 80)
	mm.IncUsage("alice", "alice/desktop", 80)

	// User total = 160. Writing 50 more to laptop: user would be 210 > 200. Blocked.
	ok, _ := mm.AllowWrite("alice", "alice/laptop", 50)
	if ok {
		t.Error("expected rejection: user total 160+50 > 200")
	}

	// Writing 10 to laptop: user total 160+10 = 170 < 200, repo 80+10 = 90 < 100. Allowed.
	ok, _ = mm.AllowWrite("alice", "alice/laptop", 10)
	if !ok {
		t.Error("expected write allowed: within both user and repo limits")
	}
}

func TestIsRepoDir(t *testing.T) {
	dir := t.TempDir()

	if isRepoDir(dir) {
		t.Error("empty dir should not be a repo dir")
	}

	// Create "data" subdir.
	if err := os.Mkdir(filepath.Join(dir, "data"), 0700); err != nil {
		t.Fatal(err)
	}
	if !isRepoDir(dir) {
		t.Error("dir with 'data' subdir should be detected as repo dir")
	}
}

func TestMultiManager_DifferentUsersIndependent(t *testing.T) {
	mm := newTestMultiManager(t, "default:user 100\n")

	// alice fills her quota
	mm.IncUsage("alice", "alice/repo", 90)
	ok, _ := mm.AllowWrite("alice", "alice/repo", 20)
	if ok {
		t.Error("expected alice to be blocked")
	}

	// bob should still be able to write
	ok, _ = mm.AllowWrite("bob", "bob/repo", 80)
	if !ok {
		t.Error("expected bob to be allowed (independent quota)")
	}
}

func TestMultiManager_WrapWriter_UpdatesUsage(t *testing.T) {
	mm := newTestMultiManager(t, "user:alice 1000\n")

	var buf bytes.Buffer
	w := mm.WrapWriter(&buf, "alice", "alice/repo")
	data := fmt.Sprintf("%0200d", 0) // 200 bytes
	if _, err := io.WriteString(w, data); err != nil {
		t.Fatal(err)
	}

	stats := mm.UserStats()
	if q := stats["alice"]; q.Used() != 200 {
		t.Errorf("expected alice usage 200, got %d", q.Used())
	}
}
