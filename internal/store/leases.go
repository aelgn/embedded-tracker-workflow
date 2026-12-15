package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// DefaultLeaseTTL is the lease duration used when a caller does not specify one,
// and the floor used when a comment by the lease holder extends a live lease.
const DefaultLeaseTTL = 2 * time.Hour

// LeaseLive reports whether the issue holds an unexpired lease at now.
func (is *Issue) LeaseLive(now time.Time) bool {
	return is.LeaseOwner != "" && is.LeaseExpiresAt != nil && is.LeaseExpiresAt.After(now)
}

// LeaseStale reports whether the issue carries a lease that has expired at now.
func (is *Issue) LeaseStale(now time.Time) bool {
	return is.LeaseOwner != "" && is.LeaseExpiresAt != nil && !is.LeaseExpiresAt.After(now)
}

func normOwner(owner string) (string, error) {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return nilOwnerErr()
	}
	if strings.ContainsAny(owner, "\r\n") {
		return "", fmt.Errorf("%w: lease owner must be a single line", ErrInvalid)
	}
	return owner, nil
}

func nilOwnerErr() (string, error) {
	return "", fmt.Errorf("%w: lease owner must not be empty", ErrInvalid)
}

// ClaimIssues acquires or renews a lease for owner on all refs atomically.
// When ttl is 0, DefaultLeaseTTL is used. When renew is true, every ref must
// already have a live lease held by owner; otherwise any unleased, expired, or
// same-owner issue in open or in_progress status is claimed.
func (s *Store) ClaimIssues(ctx context.Context, refs []string, owner string, ttl time.Duration, renew bool) ([]*Issue, error) {
	if len(refs) == 0 {
		return nil, fmt.Errorf("%w: at least one issue ref is required", ErrInvalid)
	}
	owner, err := normOwner(owner)
	if err != nil {
		return nil, err
	}
	if ttl < 0 {
		return nil, fmt.Errorf("%w: lease TTL must be positive", ErrInvalid)
	}
	if ttl == 0 {
		ttl = DefaultLeaseTTL
	}

	// Deduplicate normalized refs while preserving order.
	uniq := make([]string, 0, len(refs))
	seen := make(map[string]bool, len(refs))
	for _, r := range refs {
		key, num, err := parseRef(r)
		if err != nil {
			return nil, err
		}
		norm := fmt.Sprintf("%s-%d", key, num)
		if !seen[norm] {
			seen[norm] = true
			uniq = append(uniq, norm)
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := s.now()
	expiresAt := now.Add(ttl)

	for _, ref := range uniq {
		is, id, err := s.getIssue(ctx, tx, ref)
		if err != nil {
			return nil, err
		}
		if is.Status != "open" && is.Status != "in_progress" {
			return nil, fmt.Errorf("%w: %s is %s; reopen it before claiming", ErrConflict, is.Ref, is.Status)
		}

		live := is.LeaseLive(now)
		if live && is.LeaseOwner != owner {
			return nil, fmt.Errorf("%w: %s is leased by %s until %s", ErrConflict, is.Ref, is.LeaseOwner, is.LeaseExpiresAt.UTC().Format(time.RFC3339))
		}
		if renew && (!live || is.LeaseOwner != owner) {
			return nil, fmt.Errorf("%w: %s has no live lease held by %s", ErrConflict, is.Ref, owner)
		}

		sameLive := live && is.LeaseOwner == owner && is.Status == "in_progress"
		startedAt := is.StartedAt
		if startedAt == nil {
			startedAt = &now
		}
		updatedAt := is.UpdatedAt
		if !sameLive {
			updatedAt = now
		}

		if _, err := tx.ExecContext(ctx,
			`UPDATE issues SET status = 'in_progress', started_at = ?, updated_at = ?, lease_owner = ?, lease_expires_at = ? WHERE id = ?`,
			nullTS(startedAt), ts(updatedAt), owner, ts(expiresAt), id); err != nil {
			return nil, err
		}
	}

	out := make([]*Issue, 0, len(uniq))
	for _, ref := range uniq {
		is, _, err := s.getIssue(ctx, tx, ref)
		if err != nil {
			return nil, err
		}
		out = append(out, is)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// ReleaseIssue drops the lease on ref and transitions its status (defaulting to
// "open"). When force is false and the issue holds a live lease, owner must
// match the lease holder.
func (s *Store) ReleaseIssue(ctx context.Context, ref, owner string, force bool, status string) (*Issue, error) {
	if status == "" {
		status = "open"
	}
	if err := checkStatus(status); err != nil {
		return nil, err
	}
	owner = strings.TrimSpace(owner)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	is, id, err := s.getIssue(ctx, tx, ref)
	if err != nil {
		return nil, err
	}
	now := s.now()
	if !force && is.LeaseLive(now) {
		if owner == "" {
			return nil, fmt.Errorf("%w: %s is leased by %s until %s; pass --as or --force", ErrConflict, is.Ref, is.LeaseOwner, is.LeaseExpiresAt.UTC().Format(time.RFC3339))
		}
		if is.LeaseOwner != owner {
			return nil, fmt.Errorf("%w: %s is leased by %s until %s; pass --force to override", ErrConflict, is.Ref, is.LeaseOwner, is.LeaseExpiresAt.UTC().Format(time.RFC3339))
		}
	}

	if status != is.Status {
		is.Status = status
		if is.Status == "in_progress" && is.StartedAt == nil {
			is.StartedAt = &now
		}
		if !slices.Contains(FinishedStatuses, is.Status) {
			is.FinishedAt = nil
		} else if is.FinishedAt == nil {
			is.FinishedAt = &now
		}
	}
	is.UpdatedAt = now

	if _, err := tx.ExecContext(ctx,
		`UPDATE issues SET status = ?, updated_at = ?, started_at = ?, finished_at = ?, lease_owner = '', lease_expires_at = NULL WHERE id = ?`,
		is.Status, ts(is.UpdatedAt), nullTS(is.StartedAt), nullTS(is.FinishedAt), id); err != nil {
		return nil, err
	}
	if is, _, err = s.getIssue(ctx, tx, is.Ref); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := s.fillIssue(ctx, is, id); err != nil {
		return nil, err
	}
	return is, nil
}
