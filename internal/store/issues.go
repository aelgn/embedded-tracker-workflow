package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Issue is a numbered work item in a project, referred to as KEY-N.
type Issue struct {
	Ref            string     `json:"ref"`
	Project        string     `json:"project"`
	Number         int64      `json:"number"`
	Title          string     `json:"title"`
	Body           string     `json:"body"`
	Agents         string     `json:"agents"`
	Status         string     `json:"status"`
	Kind           string     `json:"kind"`
	Labels         []string   `json:"labels"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	LeaseOwner     string     `json:"lease_owner,omitempty"`
	LeaseExpiresAt *time.Time `json:"lease_expires_at,omitempty"`
	Epic           string     `json:"epic,omitempty"`
	Progress       *Progress  `json:"progress,omitempty"`
	Children       []*Child   `json:"children,omitempty"`
	Comments       []*Comment `json:"comments,omitempty"`
}

// Progress counts an epic's children. Closed children are excluded from
// Total and counted in Closed instead.
type Progress struct {
	Done   int `json:"done"`
	Total  int `json:"total"`
	Closed int `json:"closed"`
}

// Child summarizes an epic's child issue.
type Child struct {
	Ref    string `json:"ref"`
	Status string `json:"status"`
	Title  string `json:"title"`
}

// NewIssue holds the inputs for CreateIssueWith.
type NewIssue struct {
	Title  string   `json:"title"`
	Body   string   `json:"body"`
	Agents string   `json:"agents"`
	Labels []string `json:"labels"`
	Epic   string   `json:"epic,omitempty"`
	Kind   string   `json:"kind,omitempty"`
}

// Comment is a note attached to an issue.
type Comment struct {
	ID        int64     `json:"id"`
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// IssuePatch holds optional updates to an Issue; nil fields are left unchanged.
type IssuePatch struct {
	Title  *string   `json:"title,omitempty"`
	Body   *string   `json:"body,omitempty"`
	Status *string   `json:"status,omitempty"`
	Labels *[]string `json:"labels,omitempty"`
	Agents *string   `json:"agents,omitempty"`
	Epic   *string   `json:"epic,omitempty"`
	Kind   *string   `json:"kind,omitempty"`
}

// IssueFilter narrows ListIssues; zero fields match all issues.
type IssueFilter struct {
	Statuses []string
	Query    string
	Label    string
	Epic     string
}

const issueCols = `i.id, p.key, i.number, i.title, i.body, i.agents, i.status, i.created_at, i.updated_at,
	i.started_at, i.finished_at, i.lease_owner, i.lease_expires_at,
	COALESCE((SELECT group_concat(label, ',') FROM
		(SELECT label FROM issue_labels WHERE issue_id = i.id ORDER BY label)), ''),
	CASE WHEN p.kind = '` + EpicKind + `' THEN p.kind ELSE i.kind END,
	(SELECT ep.key || '-' || e.number FROM issues e JOIN projects ep ON ep.id = e.project_id WHERE e.id = i.epic_id),
	(SELECT COUNT(*) FROM issues c WHERE c.epic_id = i.id AND c.status = '` + statusDone + `'),
	(SELECT COUNT(*) FROM issues c WHERE c.epic_id = i.id AND c.status <> '` + statusClosed + `'),
	(SELECT COUNT(*) FROM issues c WHERE c.epic_id = i.id AND c.status = '` + statusClosed + `')`

// CheckIssueKind returns an ErrInvalid error unless kind is one of IssueKinds.
func CheckIssueKind(kind string) error {
	return checkOneOf("issue kind", kind, IssueKinds)
}

func checkStatus(st string) error {
	return checkOneOf("status", st, Statuses)
}

func checkKindIn(projectKind, kind string) error {
	if projectKind == EpicKind && kind != EpicKind {
		return fmt.Errorf("%w: issues in an epic project are epics, kind %s is not allowed", ErrInvalid, kind)
	}
	return nil
}

func effectiveKind(projectKind, kind string) string {
	if projectKind == EpicKind {
		return EpicKind
	}
	return kind
}

func normLabel(l string) string {
	return strings.ToLower(strings.TrimSpace(l))
}

func normLabels(labels []string) ([]string, error) {
	out := []string{}
	for _, raw := range labels {
		l := normLabel(raw)
		if !labelRe.MatchString(l) {
			return nil, fmt.Errorf("%w: label %q: use a-z, 0-9, '.', '_' and '-', starting with a letter or digit, at most 40 characters", ErrInvalid, l)
		}
		out = append(out, l)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func scanIssue(r scanner) (*Issue, int64, error) {
	var is Issue
	var id int64
	var created, updated, labels string
	var started, finished, leaseExpires, epic sql.NullString
	var pr Progress
	if err := r.Scan(
		&id, &is.Project, &is.Number, &is.Title, &is.Body, &is.Agents, &is.Status,
		&created, &updated, &started, &finished, &is.LeaseOwner, &leaseExpires, &labels, &is.Kind, &epic,
		&pr.Done, &pr.Total, &pr.Closed,
	); err != nil {
		return nil, 0, err
	}
	is.Ref = fmt.Sprintf("%s-%d", is.Project, is.Number)
	is.Epic = epic.String
	if is.Kind == EpicKind {
		is.Progress = &pr
	}
	is.Labels = []string{}
	if labels != "" {
		is.Labels = strings.Split(labels, ",")
	}

	var err error
	if is.CreatedAt, err = parseTS(created); err != nil {
		return nil, 0, fmt.Errorf("issue %s: %w", is.Ref, err)
	}
	if is.UpdatedAt, err = parseTS(updated); err != nil {
		return nil, 0, fmt.Errorf("issue %s: %w", is.Ref, err)
	}
	if is.StartedAt, err = parseNullTS(started); err != nil {
		return nil, 0, fmt.Errorf("issue %s: %w", is.Ref, err)
	}
	if is.FinishedAt, err = parseNullTS(finished); err != nil {
		return nil, 0, fmt.Errorf("issue %s: %w", is.Ref, err)
	}
	if is.LeaseExpiresAt, err = parseNullTS(leaseExpires); err != nil {
		return nil, 0, fmt.Errorf("issue %s: %w", is.Ref, err)
	}
	return &is, id, nil
}

func setLabels(ctx context.Context, tx *sql.Tx, issueID int64, labels []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM issue_labels WHERE issue_id = ?`, issueID); err != nil {
		return err
	}
	for _, l := range labels {
		if _, err := tx.ExecContext(ctx, `INSERT INTO issue_labels (issue_id, label) VALUES (?, ?)`, issueID, l); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) getIssue(ctx context.Context, db querier, ref string) (*Issue, int64, error) {
	key, n, err := parseRef(ref)
	if err != nil {
		return nil, 0, err
	}
	is, id, err := scanIssue(db.QueryRowContext(ctx,
		`SELECT `+issueCols+` FROM issues i JOIN projects p ON p.id = i.project_id
		 WHERE p.key = ? AND i.number = ?`, key, n))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, fmt.Errorf("%w: issue %s-%d", ErrNotFound, key, n)
	}
	return is, id, err
}

func (s *Store) fillIssue(ctx context.Context, is *Issue, id int64) error {
	var err error
	if is.Comments, err = s.listComments(ctx, id); err != nil {
		return err
	}
	if is.Progress == nil {
		return nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT p.key, i.number, i.status, i.title
		 FROM issues i JOIN projects p ON p.id = i.project_id
		 WHERE i.epic_id = ? ORDER BY p.key, i.number`, id)
	if err != nil {
		return err
	}
	defer rows.Close()

	is.Children = []*Child{}
	for rows.Next() {
		var c Child
		var key string
		var num int64
		if err := rows.Scan(&key, &num, &c.Status, &c.Title); err != nil {
			return err
		}
		c.Ref = fmt.Sprintf("%s-%d", key, num)
		is.Children = append(is.Children, &c)
	}
	return rows.Err()
}

func resolveEpicID(ctx context.Context, tx *sql.Tx, pid int64, effectiveIssueKind, ref string) (any, error) {
	if ref == "" {
		return nil, nil
	}
	if effectiveIssueKind == EpicKind {
		return nil, fmt.Errorf("%w: an epic can't have an epic", ErrInvalid)
	}
	key, num, err := parseRef(ref)
	if err != nil {
		return nil, err
	}
	var id, epicProjectID int64
	var projectKind, epicKind string
	err = tx.QueryRowContext(ctx,
		`SELECT i.id, i.project_id, p.kind, i.kind
		 FROM issues i JOIN projects p ON p.id = i.project_id
		 WHERE p.key = ? AND i.number = ?`, key, num,
	).Scan(&id, &epicProjectID, &projectKind, &epicKind)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: epic %s-%d does not exist", ErrInvalid, key, num)
	}
	if err != nil {
		return nil, err
	}
	switch {
	case projectKind == EpicKind:
	case epicKind == EpicKind && epicProjectID != pid:
		return nil, fmt.Errorf("%w: epic %s-%d takes children from its own project only", ErrInvalid, key, num)
	case epicKind != EpicKind:
		return nil, fmt.Errorf("%w: %s-%d is not an epic", ErrInvalid, key, num)
	}
	return id, nil
}

// CreateIssueWith adds an open issue to projectKey, numbered sequentially per
// project. An empty in.Kind defaults to the first entry in IssueKinds (or epic
// inside an epic project).
func (s *Store) CreateIssueWith(ctx context.Context, projectKey string, in NewIssue) (*Issue, error) {
	title, err := normTitle(in.Title)
	if err != nil {
		return nil, err
	}
	labels, err := normLabels(in.Labels)
	if err != nil {
		return nil, err
	}
	if in.Kind != "" {
		if err := CheckIssueKind(in.Kind); err != nil {
			return nil, err
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	projectKey = strings.ToUpper(projectKey)
	pid, next, err := nextNumber(ctx, tx, issuesTable, projectKey)
	if err != nil {
		return nil, err
	}
	var projectKind string
	if err := tx.QueryRowContext(ctx, `SELECT kind FROM projects WHERE id = ?`, pid).Scan(&projectKind); err != nil {
		return nil, err
	}
	kind := in.Kind
	if kind == "" {
		kind = IssueKinds[0]
	} else if err := checkKindIn(projectKind, kind); err != nil {
		return nil, err
	}

	epic, err := resolveEpicID(ctx, tx, pid, effectiveKind(projectKind, kind), in.Epic)
	if err != nil {
		return nil, err
	}

	now := s.now()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO issues (project_id, number, title, body, agents, status, created_at, updated_at, epic_id, kind)
		 VALUES (?, ?, ?, ?, ?, 'open', ?, ?, ?, ?)`,
		pid, next, title, in.Body, in.Agents, ts(now), ts(now), epic, kind)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	if err := setLabels(ctx, tx, id, labels); err != nil {
		return nil, err
	}
	is, _, err := s.getIssue(ctx, tx, fmt.Sprintf("%s-%d", projectKey, next))
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return is, nil
}

// ListIssues lists a project's issues, or every project's when projectKey is empty.
func (s *Store) ListIssues(ctx context.Context, projectKey string, f IssueFilter) ([]*Issue, error) {
	query := `SELECT ` + issueCols + ` FROM issues i JOIN projects p ON p.id = i.project_id WHERE 1=1`
	var args []any

	if projectKey != "" {
		if _, err := s.GetProject(ctx, projectKey); err != nil {
			return nil, err
		}
		query += ` AND p.key = ?`
		args = append(args, strings.ToUpper(projectKey))
	}
	if clause, statusArgs, err := statusFilterClause("i.status", f.Statuses, checkStatus); err != nil {
		return nil, err
	} else if clause != "" {
		query += clause
		args = append(args, statusArgs...)
	}
	if f.Query != "" {
		query += ` AND (i.title LIKE ? ESCAPE '\' OR i.body LIKE ? ESCAPE '\')`
		like := likePattern(f.Query)
		args = append(args, like, like)
	}
	if label := normLabel(f.Label); label != "" {
		query += ` AND EXISTS (SELECT 1 FROM issue_labels l WHERE l.issue_id = i.id AND l.label = ?)`
		args = append(args, label)
	}
	if f.Epic != "" {
		_, id, err := s.getIssue(ctx, s.db, f.Epic)
		if err != nil {
			return nil, err
		}
		query += ` AND i.epic_id = ?`
		args = append(args, id)
	}

	query += ` ORDER BY p.key, i.number`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []*Issue{}
	for rows.Next() {
		is, _, err := scanIssue(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, is)
	}
	return out, rows.Err()
}

// ListLabels returns the sorted distinct labels on a project's issues, or across
// all projects when projectKey is empty.
func (s *Store) ListLabels(ctx context.Context, projectKey string) ([]string, error) {
	query := `SELECT DISTINCT l.label FROM issue_labels l`
	var args []any
	if projectKey != "" {
		if _, err := s.GetProject(ctx, projectKey); err != nil {
			return nil, err
		}
		query += ` JOIN issues i ON i.id = l.issue_id JOIN projects p ON p.id = i.project_id WHERE p.key = ?`
		args = append(args, strings.ToUpper(projectKey))
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY l.label`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []string{}
	for rows.Next() {
		var label string
		if err := rows.Scan(&label); err != nil {
			return nil, err
		}
		out = append(out, label)
	}
	return out, rows.Err()
}

// GetIssue returns the issue with its comments and, if it is an epic, its children.
func (s *Store) GetIssue(ctx context.Context, ref string) (*Issue, error) {
	is, id, err := s.getIssue(ctx, s.db, ref)
	if err != nil {
		return nil, err
	}
	if err := s.fillIssue(ctx, is, id); err != nil {
		return nil, err
	}
	return is, nil
}

// UpdateIssue applies patch to an issue and returns the updated issue (with
// comments and children loaded). It bumps updated_at unless patch only sets Agents.
func (s *Store) UpdateIssue(ctx context.Context, ref string, patch IssuePatch) (*Issue, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	is, id, err := s.getIssue(ctx, tx, ref)
	if err != nil {
		return nil, err
	}
	if patch.Title != nil {
		if is.Title, err = normTitle(*patch.Title); err != nil {
			return nil, err
		}
	}
	if patch.Body != nil {
		is.Body = *patch.Body
	}
	if patch.Status != nil {
		if err := checkStatus(*patch.Status); err != nil {
			return nil, err
		}
		if *patch.Status != is.Status {
			is.Status = *patch.Status
			now := s.now()
			if is.Status == "in_progress" && is.StartedAt == nil {
				is.StartedAt = &now
			}
			if !slices.Contains(FinishedStatuses, is.Status) {
				is.FinishedAt = nil
			} else if is.FinishedAt == nil {
				is.FinishedAt = &now
			}
		}
		if *patch.Status != "in_progress" {
			is.LeaseOwner = ""
			is.LeaseExpiresAt = nil
		}
	}
	if patch.Labels != nil {
		if is.Labels, err = normLabels(*patch.Labels); err != nil {
			return nil, err
		}
		if err := setLabels(ctx, tx, id, is.Labels); err != nil {
			return nil, err
		}
	}
	if patch.Agents != nil {
		is.Agents = *patch.Agents
	}
	if patch.Agents == nil || patch != (IssuePatch{Agents: patch.Agents}) {
		is.UpdatedAt = s.now()
	}

	query := `UPDATE issues SET title = ?, body = ?, agents = ?, status = ?, updated_at = ?, started_at = ?, finished_at = ?, lease_owner = ?, lease_expires_at = ?`
	args := []any{is.Title, is.Body, is.Agents, is.Status, ts(is.UpdatedAt), nullTS(is.StartedAt), nullTS(is.FinishedAt), is.LeaseOwner, nullTS(is.LeaseExpiresAt)}

	if patch.Epic != nil || patch.Kind != nil {
		var pid int64
		var projectKind, kind string
		if err := tx.QueryRowContext(ctx,
			`SELECT i.project_id, p.kind, i.kind FROM issues i JOIN projects p ON p.id = i.project_id WHERE i.id = ?`, id,
		).Scan(&pid, &projectKind, &kind); err != nil {
			return nil, err
		}
		if patch.Kind != nil {
			if err := CheckIssueKind(*patch.Kind); err != nil {
				return nil, err
			}
			if err := checkKindIn(projectKind, *patch.Kind); err != nil {
				return nil, err
			}
			kind = *patch.Kind
			query += `, kind = ?`
			args = append(args, kind)
		}
		effKind := effectiveKind(projectKind, kind)
		if patch.Epic != nil {
			epic, err := resolveEpicID(ctx, tx, pid, effKind, *patch.Epic)
			if err != nil {
				return nil, err
			}
			query += `, epic_id = ?`
			args = append(args, epic)
		}
		if err := checkIssueKindSwitch(ctx, tx, id, is, effKind, patch.Epic != nil); err != nil {
			return nil, err
		}
	}

	if _, err := tx.ExecContext(ctx, query+` WHERE id = ?`, append(args, id)...); err != nil {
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

func checkIssueKindSwitch(ctx context.Context, tx *sql.Tx, id int64, is *Issue, targetKind string, relinked bool) error {
	if targetKind == is.Kind {
		return nil
	}
	if targetKind == EpicKind {
		if is.Epic != "" && !relinked {
			return fmt.Errorf("%w: %s is a child of %s; unlink it before making it an epic", ErrConflict, is.Ref, is.Epic)
		}
		return nil
	}
	var childCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM issues WHERE epic_id = ?`, id).Scan(&childCount); err != nil {
		return err
	}
	if childCount > 0 {
		return fmt.Errorf("%w: epic %s has %d child(ren)", ErrConflict, is.Ref, childCount)
	}
	return nil
}

// AddComment appends a comment to an issue and bumps its updated_at timestamp.
func (s *Store) AddComment(ctx context.Context, ref, author, body string) (*Comment, error) {
	if strings.TrimSpace(body) == "" {
		return nil, fmt.Errorf("%w: comment body must not be empty", ErrInvalid)
	}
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
	res, err := tx.ExecContext(ctx,
		`INSERT INTO comments (issue_id, author, body, created_at) VALUES (?, ?, ?, ?)`,
		id, author, body, ts(now))
	if err != nil {
		return nil, err
	}
	if author != "" && is.LeaseOwner == author && is.LeaseLive(now) {
		extended := now.Add(DefaultLeaseTTL)
		if extended.After(*is.LeaseExpiresAt) {
			if _, err := tx.ExecContext(ctx, `UPDATE issues SET updated_at = ?, lease_expires_at = ? WHERE id = ?`, ts(now), ts(extended), id); err != nil {
				return nil, err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `UPDATE issues SET updated_at = ? WHERE id = ?`, ts(now), id); err != nil {
				return nil, err
			}
		}
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE issues SET updated_at = ? WHERE id = ?`, ts(now), id); err != nil {
			return nil, err
		}
	}
	cid, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Comment{ID: cid, Author: author, Body: body, CreatedAt: now}, nil
}

// ListComments returns an issue's comments ordered oldest first.
func (s *Store) ListComments(ctx context.Context, ref string) ([]*Comment, error) {
	_, id, err := s.getIssue(ctx, s.db, ref)
	if err != nil {
		return nil, err
	}
	return s.listComments(ctx, id)
}

func (s *Store) listComments(ctx context.Context, issueID int64) ([]*Comment, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, author, body, created_at FROM comments WHERE issue_id = ? ORDER BY id`, issueID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []*Comment{}
	for rows.Next() {
		var c Comment
		var created string
		if err := rows.Scan(&c.ID, &c.Author, &c.Body, &created); err != nil {
			return nil, err
		}
		if c.CreatedAt, err = parseTS(created); err != nil {
			return nil, fmt.Errorf("comment %d: %w", c.ID, err)
		}
		out = append(out, &c)
	}
	return out, rows.Err()
}

// PruneIssues deletes finished issues (along with their comments and labels)
// that were last updated more than olderThan ago, in projectKey or across all
// projects when projectKey is empty, returning the matched issues. When dryRun
// is true, nothing is deleted. Each project's highest-numbered issue is
// preserved so issue numbers are never reused, as are children of unfinished
// epics and epics with unfinished children.
func (s *Store) PruneIssues(ctx context.Context, projectKey string, olderThan time.Duration, dryRun bool) ([]*Issue, error) {
	if olderThan < 0 {
		return nil, fmt.Errorf("%w: prune age must not be negative", ErrInvalid)
	}
	finished := `('` + strings.Join(FinishedStatuses, `','`) + `')`
	query := `SELECT ` + issueCols + ` FROM issues i JOIN projects p ON p.id = i.project_id
		WHERE i.status IN ` + finished + `
		AND i.number < (SELECT MAX(number) FROM issues WHERE project_id = i.project_id)
		AND NOT EXISTS (SELECT 1 FROM issues e WHERE e.id = i.epic_id AND e.status NOT IN ` + finished + `)
		AND NOT EXISTS (SELECT 1 FROM issues c WHERE c.epic_id = i.id AND c.status NOT IN ` + finished + `)`
	var args []any
	if projectKey != "" {
		if _, err := s.GetProject(ctx, projectKey); err != nil {
			return nil, err
		}
		query += ` AND p.key = ?`
		args = append(args, strings.ToUpper(projectKey))
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, query+` ORDER BY p.key, i.number`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// Compare timestamps in Go since RFC3339Nano strings do not sort reliably as text.
	cutoff := s.now().Add(-olderThan)
	out := []*Issue{}
	var ids []int64
	for rows.Next() {
		is, id, err := scanIssue(rows)
		if err != nil {
			return nil, err
		}
		if is.UpdatedAt.Before(cutoff) {
			out = append(out, is)
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	if dryRun {
		return out, nil
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `DELETE FROM issues WHERE id = ?`, id); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}
