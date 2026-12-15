package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestClaimAndConflict(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	mustProject(t, s, "APP")
	if _, err := s.CreateIssueWith(ctx, "APP", NewIssue{Title: "First"}); err != nil {
		t.Fatal(err)
	}

	// Claim with default TTL.
	got, err := s.ClaimIssues(ctx, []string{"APP-1"}, "antigravity", 0, false)
	if err != nil {
		t.Fatalf("ClaimIssues: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1", len(got))
	}
	is := got[0]
	if is.Status != "in_progress" || is.LeaseOwner != "antigravity" {
		t.Fatalf("got status=%q owner=%q", is.Status, is.LeaseOwner)
	}
	wantExp := now.Add(DefaultLeaseTTL)
	if is.LeaseExpiresAt == nil || !is.LeaseExpiresAt.Equal(wantExp) {
		t.Fatalf("expires = %v, want %v", is.LeaseExpiresAt, wantExp)
	}
	if !is.LeaseLive(now) || is.LeaseStale(now) {
		t.Fatalf("expected live lease at %v", now)
	}

	// Another owner fails with holder and expiry.
	_, err = s.ClaimIssues(ctx, []string{"APP-1"}, "claude", time.Hour, false)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("want ErrConflict, got %v", err)
	}
	if !strings.Contains(err.Error(), "antigravity") || !strings.Contains(err.Error(), wantExp.Format(time.RFC3339)) {
		t.Fatalf("conflict error should name holder and expiry, got: %v", err)
	}

	// Same owner re-claiming renews without bumping updated_at or resetting started_at.
	origUpdated := is.UpdatedAt
	origStarted := *is.StartedAt
	now = now.Add(30 * time.Minute)
	got, err = s.ClaimIssues(ctx, []string{"APP-1"}, "antigravity", 3*time.Hour, false)
	if err != nil {
		t.Fatalf("re-claim: %v", err)
	}
	if !got[0].LeaseExpiresAt.Equal(now.Add(3 * time.Hour)) {
		t.Fatalf("renewed expires = %v, want %v", got[0].LeaseExpiresAt, now.Add(3*time.Hour))
	}
	if !got[0].UpdatedAt.Equal(origUpdated) {
		t.Fatalf("updated_at changed on renew: %v -> %v", origUpdated, got[0].UpdatedAt)
	}
	if !got[0].StartedAt.Equal(origStarted) {
		t.Fatalf("started_at changed on renew: %v -> %v", origStarted, got[0].StartedAt)
	}

	// After TTL passes, lease is stale and another owner can claim it.
	now = now.Add(3 * time.Hour)
	stale, err := s.GetIssue(ctx, "APP-1")
	if err != nil {
		t.Fatal(err)
	}
	if !stale.LeaseStale(now) || stale.LeaseLive(now) {
		t.Fatalf("expected stale lease at %v", now)
	}
	got, err = s.ClaimIssues(ctx, []string{"APP-1"}, "claude", time.Hour, false)
	if err != nil {
		t.Fatalf("claim after expiry: %v", err)
	}
	if got[0].LeaseOwner != "claude" {
		t.Fatalf("owner = %q, want claude", got[0].LeaseOwner)
	}
}

func TestClaimRenewStrictAndAtomic(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	mustProject(t, s, "APP")
	if _, err := s.CreateIssueWith(ctx, "APP", NewIssue{Title: "One"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateIssueWith(ctx, "APP", NewIssue{Title: "Two"}); err != nil {
		t.Fatal(err)
	}

	// --renew on unleased issue fails.
	if _, err := s.ClaimIssues(ctx, []string{"APP-1"}, "alice", time.Hour, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("want ErrConflict on unleased renew, got %v", err)
	}

	// Claim APP-2 as bob; then atomic multi-ref claim [APP-1, APP-2] as alice must fail and leave APP-1 untouched.
	if _, err := s.ClaimIssues(ctx, []string{"APP-2"}, "bob", time.Hour, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimIssues(ctx, []string{"APP-1", "APP-2"}, "alice", time.Hour, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("want ErrConflict on multi-ref claim, got %v", err)
	}
	is1, err := s.GetIssue(ctx, "APP-1")
	if err != nil {
		t.Fatal(err)
	}
	if is1.Status != "open" || is1.LeaseOwner != "" {
		t.Fatalf("APP-1 should be rolled back, got status=%q owner=%q", is1.Status, is1.LeaseOwner)
	}

	// --renew succeeds when held by same owner, fails after expiry.
	if _, err := s.ClaimIssues(ctx, []string{"APP-2"}, "bob", 2*time.Hour, true); err != nil {
		t.Fatalf("strict renew failed: %v", err)
	}
	now = now.Add(2 * time.Hour)
	if _, err := s.ClaimIssues(ctx, []string{"APP-2"}, "bob", time.Hour, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("want ErrConflict on expired renew, got %v", err)
	}
}

func TestCommentRenewsLeaseWithoutShortening(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	mustProject(t, s, "APP")
	if _, err := s.CreateIssueWith(ctx, "APP", NewIssue{Title: "Long task"}); err != nil {
		t.Fatal(err)
	}

	// Claim with 6h TTL; commenting 10m later must NOT shorten to 2h.
	if _, err := s.ClaimIssues(ctx, []string{"APP-1"}, "alice", 6*time.Hour, false); err != nil {
		t.Fatal(err)
	}
	origExp := now.Add(6 * time.Hour)
	now = now.Add(10 * time.Minute)
	if _, err := s.AddComment(ctx, "APP-1", "alice", "making progress"); err != nil {
		t.Fatal(err)
	}
	is, err := s.GetIssue(ctx, "APP-1")
	if err != nil {
		t.Fatal(err)
	}
	if !is.LeaseExpiresAt.Equal(origExp) {
		t.Fatalf("comment shortened lease: got %v, want %v", is.LeaseExpiresAt, origExp)
	}

	// Comment by another author does NOT extend.
	now = now.Add(5 * time.Hour) // 50m left
	if _, err := s.AddComment(ctx, "APP-1", "bob", "checking in"); err != nil {
		t.Fatal(err)
	}
	is, err = s.GetIssue(ctx, "APP-1")
	if err != nil {
		t.Fatal(err)
	}
	if !is.LeaseExpiresAt.Equal(origExp) {
		t.Fatalf("non-holder comment extended lease: got %v, want %v", is.LeaseExpiresAt, origExp)
	}

	// Comment by holder now extends to now + DefaultLeaseTTL.
	if _, err := s.AddComment(ctx, "APP-1", "alice", "still working"); err != nil {
		t.Fatal(err)
	}
	is, err = s.GetIssue(ctx, "APP-1")
	if err != nil {
		t.Fatal(err)
	}
	if !is.LeaseExpiresAt.Equal(now.Add(DefaultLeaseTTL)) {
		t.Fatalf("holder comment did not extend: got %v, want %v", is.LeaseExpiresAt, now.Add(DefaultLeaseTTL))
	}
}

func TestReleaseAndStatusClearing(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	mustProject(t, s, "APP")
	if _, err := s.CreateIssueWith(ctx, "APP", NewIssue{Title: "Task"}); err != nil {
		t.Fatal(err)
	}

	if _, err := s.ClaimIssues(ctx, []string{"APP-1"}, "alice", time.Hour, false); err != nil {
		t.Fatal(err)
	}

	// Wrong owner cannot release without --force.
	if _, err := s.ReleaseIssue(ctx, "APP-1", "bob", false, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("want ErrConflict on non-owner release, got %v", err)
	}

	// Force release works without owner and returns status to open.
	is, err := s.ReleaseIssue(ctx, "APP-1", "", true, "")
	if err != nil {
		t.Fatalf("force release: %v", err)
	}
	if is.Status != "open" || is.LeaseOwner != "" || is.LeaseExpiresAt != nil {
		t.Fatalf("after release: status=%q owner=%q exp=%v", is.Status, is.LeaseOwner, is.LeaseExpiresAt)
	}

	// Re-claim then finish via UpdateIssue clears lease; claiming done issue fails.
	if _, err := s.ClaimIssues(ctx, []string{"APP-1"}, "alice", time.Hour, false); err != nil {
		t.Fatal(err)
	}
	done := "done"
	is, err = s.UpdateIssue(ctx, "APP-1", IssuePatch{Status: &done})
	if err != nil {
		t.Fatal(err)
	}
	if is.LeaseOwner != "" || is.LeaseExpiresAt != nil {
		t.Fatalf("done did not clear lease: owner=%q exp=%v", is.LeaseOwner, is.LeaseExpiresAt)
	}
	if _, err := s.ClaimIssues(ctx, []string{"APP-1"}, "alice", time.Hour, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("claiming done issue should fail with ErrConflict, got %v", err)
	}
}
