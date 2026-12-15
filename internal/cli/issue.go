package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bysse/embedded-tracker-workflow/internal/client"
	"github.com/bysse/embedded-tracker-workflow/internal/store"
)

// statusShortcuts maps status transition verbs to target issue statuses.
var statusShortcuts = map[string]string{
	"start":  "in_progress",
	"review": "review",
	"done":   "done",
	"close":  "closed",
	"reopen": "open",
}

// finishShortcuts are status verbs that accept --commit, --where, and --author.
var finishShortcuts = []string{"review", "done", "close"}

// defaultPruneDays is the default age threshold for pruning finished issues.
const defaultPruneDays = 90

// issueSubs maps issue subcommand aliases to canonical names.
var issueSubs = map[string]string{
	"ls": "ls", "list": "ls",
	"add": "add", "new": "add", "create": "add",
	"show": "show", "get": "show", "view": "show",
	"set": "set", "edit": "set", "update": "set",
	"claim":   "claim",
	"release": "release",
	"prune":   "prune",
}

// issueFlags returns the subcommand-specific flags for issue.
func issueFlags(sub string) []flagSpec {
	if slices.Contains(finishShortcuts, sub) {
		author := commentFlags()[0]
		author.desc = "author of the --commit comment"
		return []flagSpec{
			{long: "commit", value: true, desc: `comment "fixed in <hash> <subject>" of this git revision`},
			{long: "where", value: true, desc: "replace the agents field's where: line"},
			author,
		}
	}
	switch issueSubs[sub] {
	case "ls":
		return []flagSpec{
			{long: "status", short: "s", value: true, values: store.Statuses, desc: "status filter"},
			{long: "query", short: "q", value: true, desc: "text search"},
			{long: "label", short: "l", value: true, labels: true, desc: "label filter"},
			{long: "epic", value: true, epics: true, desc: "children of this epic"},
			{long: "all", short: "a", desc: "include done/closed"},
		}
	case "add":
		return []flagSpec{
			{long: "body", short: "b", value: true, desc: `body ("-" reads stdin)`},
			{long: "agents", value: true, desc: `notes for agents ("-" reads stdin)`},
			{long: "label", short: "l", value: true, labels: true, desc: "labels"},
			{long: "epic", value: true, epics: true, desc: "epic (ref)"},
			{long: "kind", value: true, values: store.IssueKinds, desc: "issue kind"},
		}
	case "set":
		return []flagSpec{
			{long: "body", short: "b", value: true, desc: `new body ("-" reads stdin)`},
			{long: "agents", value: true, desc: `new notes for agents ("-" reads stdin)`},
			{long: "title", short: "t", value: true, desc: "new title"},
			{long: "status", short: "s", value: true, values: store.Statuses, desc: "new status"},
			{long: "label", short: "l", value: true, labels: true, desc: "new labels"},
			{long: "epic", value: true, epics: true, desc: `new epic (ref; "" clears it)`},
			{long: "kind", value: true, values: store.IssueKinds, desc: "new issue kind"},
		}
	case "claim":
		return []flagSpec{
			{long: "as", value: true, desc: "lease owner name"},
			{long: "ttl", value: true, def: "2h", desc: "lease duration (e.g. 2h, 30m)"},
			{long: "renew", desc: "only extend an existing live lease held by --as"},
		}
	case "release":
		return []flagSpec{
			{long: "as", value: true, desc: "lease owner name"},
			{long: "force", short: "f", desc: "release even if leased by another owner"},
			{long: "status", short: "s", value: true, def: "open", values: store.Statuses, desc: "target status"},
		}
	case "prune":
		return []flagSpec{
			{long: "days", value: true, def: strconv.Itoa(defaultPruneDays), desc: "prune issues not updated for this many days"},
			{long: "dry-run", short: "n", desc: "only list what would be pruned"},
		}
	}
	return nil
}

func commentFlags() []flagSpec {
	return []flagSpec{
		{long: "author", short: "a", value: true, def: envOr("TRACKER_AUTHOR", os.Getenv("USER")), desc: "comment author"},
	}
}

func (e *env) issue(args []string) error {
	if len(args) == 0 {
		return missingSub("issue")
	}
	if isHelp(args[0]) {
		return helpErr("issue")
	}
	sub, ok := issueSubs[args[0]]
	if _, short := statusShortcuts[args[0]]; short {
		sub, ok = args[0], true
	}
	if !ok {
		return usageErr("issue: unknown subcommand %q", args[0])
	}

	fs, cf := newFlagSet("issue "+args[0], e.stderr)
	fv := addFlags(fs, issueFlags(sub))
	pos, err := parse(fs, args[1:])
	if err != nil {
		return err
	}

	var patch store.IssuePatch
	var days int
	var note string
	switch sub {
	case "ls":
		if len(pos) > 1 {
			return usageErr("usage: et issue ls [KEY] [--status S,S] [-q TEXT] [-l LABEL] [--epic REF] [--all]")
		}
		if s := fv.str("status"); s != "" && len(splitList(s)) == 0 {
			return usageErr("issue ls: --status needs at least one status")
		}
	case "add":
		if len(pos) < 1 || len(pos) > 2 {
			return usageErr(`usage: et issue add [KEY] "Title" [-b BODY | -b -] [--agents TEXT] [-l L,L] [--epic REF] [--kind %s]`, kindsUsage())
		}
		if fv.str("body") == "-" && fv.str("agents") == "-" {
			return usageErr("issue %s: only one of -b and --agents can read stdin", sub)
		}
		if k := fv.str("kind"); k != "" {
			if err := store.CheckIssueKind(k); err != nil {
				return usageErr("issue add: %v", err)
			}
		}
	case "show":
		if len(pos) != 1 {
			return usageErr("usage: et issue show REF")
		}
	case "claim":
		if len(pos) == 0 {
			return usageErr("usage: et issue claim REF... --as NAME [--ttl DURATION] [--renew]")
		}
		if strings.TrimSpace(fv.str("as")) == "" {
			return usageErr("issue claim: --as NAME is required")
		}
		if ttl := fv.str("ttl"); ttl != "" {
			if d, err := time.ParseDuration(ttl); err != nil || d <= 0 {
				return usageErr("issue claim: --ttl must be a positive duration (e.g. 2h, 30m)")
			}
		}
	case "release":
		if len(pos) != 1 {
			return usageErr("usage: et issue release REF [--as NAME] [--force] [-s STATUS]")
		}
		if s := fv.str("status"); s != "" && !slices.Contains(store.Statuses, s) {
			return usageErr("issue release: unknown status %q", s)
		}
	case "prune":
		if len(pos) > 1 {
			return usageErr("usage: et issue prune [KEY] [--days N] [--dry-run]")
		}
		if days, err = strconv.Atoi(fv.str("days")); err != nil || days < 0 {
			return usageErr("issue prune: --days needs a whole number of days, 0 or more")
		}
	case "set":
		if len(pos) != 1 {
			return usageErr("usage: et issue set REF [--status S] [--title T] [-b BODY | -b -] [--agents TEXT] [-l L,L] [--epic REF] [--kind %s]", kindsUsage())
		}
		if fv.str("body") == "-" && fv.str("agents") == "-" {
			return usageErr("issue %s: only one of -b and --agents can read stdin", sub)
		}
		if t, ok := fv.given("title"); ok {
			patch.Title = &t
		}
		if s, ok := fv.given("status"); ok {
			patch.Status = &s
		}
		if raw, ok := fv.given("body"); ok {
			b, err := e.readArg(raw)
			if err != nil {
				return err
			}
			patch.Body = &b
		}
		if raw, ok := fv.given("agents"); ok {
			a, err := e.readArg(raw)
			if err != nil {
				return err
			}
			patch.Agents = &a
		}
		if l, ok := fv.given("label"); ok {
			ls := splitList(l)
			patch.Labels = &ls
		}
		if ep, ok := fv.given("epic"); ok {
			patch.Epic = &ep
		}
		if k, ok := fv.given("kind"); ok {
			if err := store.CheckIssueKind(k); err != nil {
				return usageErr("issue set: %v", err)
			}
			patch.Kind = &k
		}
		if patch == (store.IssuePatch{}) {
			return usageErr("issue set: nothing to change (use --status, --title, -b, --agents, -l, --epic or --kind)")
		}
	default: // status shortcut
		if len(pos) == 0 {
			if slices.Contains(finishShortcuts, sub) {
				return usageErr("usage: et issue %s REF... [--commit REV] [--where TEXT] [-a NAME]", sub)
			}
			return usageErr("usage: et issue %s REF...", sub)
		}
		st := statusShortcuts[sub]
		patch.Status = &st
		if slices.Contains(finishShortcuts, sub) {
			if rev, ok := fv.given("commit"); ok {
				if note, err = commitNote(rev); err != nil {
					return err
				}
			}
		}
	}

	c, err := cf.client(e.ctx)
	if err != nil {
		return err
	}
	switch sub {
	case "ls":
		var key string
		if len(pos) == 1 || fv.str("epic") == "" {
			if key, err = e.optionalKey(c, pos); err != nil {
				return err
			}
		}
		var statuses []string
		switch status := fv.str("status"); {
		case status != "":
			statuses = splitList(status)
		case !fv.bool("all"):
			statuses = store.ActiveStatuses
		}
		is, raw, err := c.ListIssues(e.ctx, key, store.IssueFilter{
			Statuses: statuses,
			Query:    fv.str("query"),
			Label:    fv.str("label"),
			Epic:     fv.str("epic"),
		})
		if err != nil {
			return err
		}
		if cf.json {
			e.printRaw(raw)
			return nil
		}
		epics := slices.ContainsFunc(is, func(i *store.Issue) bool { return i.Progress != nil })
		leased := slices.ContainsFunc(is, func(i *store.Issue) bool { return i.LeaseOwner != "" })
		now := time.Now()
		tw := e.table()
		var hdr strings.Builder
		hdr.WriteString("REF\tSTATUS")
		if epics {
			hdr.WriteString("\tPROGRESS")
		}
		if leased {
			hdr.WriteString("\tLEASE")
		}
		hdr.WriteString("\tUPDATED\tLABELS\tTITLE")
		fmt.Fprintln(tw, hdr.String())
		for _, i := range is {
			st := i.Status
			if i.LeaseStale(now) {
				st += " (stale)"
			}
			fmt.Fprintf(tw, "%s\t%s\t", i.Ref, st)
			if epics {
				fmt.Fprintf(tw, "%s\t", progressCell(i.Progress))
			}
			if leased {
				fmt.Fprintf(tw, "%s\t", leaseCell(i, now))
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\n", i.UpdatedAt.Local().Format(timeFormat), strings.Join(i.Labels, ","), oneLine(i.Title, 70))
		}
		return tw.Flush()

	case "add":
		b, err := e.readArg(fv.str("body"))
		if err != nil {
			return err
		}
		a, err := e.readArg(fv.str("agents"))
		if err != nil {
			return err
		}
		key, err := e.keyArg(c, pos, 2, "issue add")
		if err != nil {
			return err
		}
		is, raw, err := c.CreateIssueWith(e.ctx, key, store.NewIssue{
			Title:  pos[len(pos)-1],
			Body:   b,
			Agents: a,
			Labels: splitList(fv.str("label")),
			Epic:   fv.str("epic"),
			Kind:   fv.str("kind"),
		})
		if err != nil {
			return err
		}
		if cf.json {
			e.printRaw(raw)
			return nil
		}
		fmt.Fprintf(e.stdout, "created %s: %s\n", is.Ref, is.Title)
		return nil

	case "show":
		is, raw, err := c.GetIssue(e.ctx, pos[0])
		if err != nil {
			return err
		}
		if cf.json {
			e.printRaw(raw)
			return nil
		}
		var epic *store.Issue
		if is.Epic != "" {
			epic, _, _ = c.GetIssue(e.ctx, is.Epic)
		}
		e.printIssue(is, epic)
		return nil

	case "claim":
		is, raw, err := c.ClaimIssues(e.ctx, pos, fv.str("as"), fv.str("ttl"), fv.bool("renew"))
		if err != nil {
			return err
		}
		if cf.json {
			e.printRaw(raw)
			return nil
		}
		for _, i := range is {
			fmt.Fprintf(e.stdout, "%s [%s] claimed by %s until %s  %s\n",
				i.Ref, i.Status, i.LeaseOwner, i.LeaseExpiresAt.Local().Format(timeFormat), i.Title)
		}
		return nil

	case "release":
		is, raw, err := c.ReleaseIssue(e.ctx, pos[0], fv.str("as"), fv.bool("force"), fv.str("status"))
		if err != nil {
			return err
		}
		if cf.json {
			e.printRaw(raw)
			return nil
		}
		fmt.Fprintf(e.stdout, "%s [%s] %s\n", is.Ref, is.Status, is.Title)
		return nil

	case "prune":
		key, err := e.optionalKey(c, pos)
		if err != nil {
			return err
		}
		dry := fv.bool("dry-run")
		is, raw, err := c.PruneIssues(e.ctx, key, days, dry)
		if err != nil {
			return err
		}
		if cf.json {
			e.printRaw(raw)
			return nil
		}
		verb := "pruned"
		if dry {
			verb = "would prune"
		}
		for _, i := range is {
			fmt.Fprintf(e.stdout, "%s %s [%s] %s\n", verb, i.Ref, i.Status, oneLine(i.Title, 70))
		}
		if len(is) == 0 {
			fmt.Fprintf(e.stdout, "nothing to prune: no done or closed issues untouched for %d days\n", days)
		}
		return nil
	}

	if sub == "set" {
		return e.patchIssue(c, cf, pos[0], patch)
	}
	var author, where string
	var setWhere bool
	if slices.Contains(finishShortcuts, sub) {
		author = fv.str("author")
		where, setWhere = fv.given("where")
	}
	return e.shortcut(c, cf, pos, patch, note, author, where, setWhere)
}

func (e *env) optionalKey(c *client.Client, pos []string) (string, error) {
	if len(pos) == 1 {
		return pos[0], nil
	}
	key, _, err := e.repoKey(c)
	return key, err
}

// shortcut verifies every ref exists before applying optional comment/where updates and patching status.
func (e *env) shortcut(c *client.Client, cf *clientFlags, refs []string, patch store.IssuePatch, note, author, where string, setWhere bool) error {
	issues := make([]*store.Issue, len(refs))
	for i, ref := range refs {
		is, _, err := c.GetIssue(e.ctx, ref)
		if err != nil {
			return err
		}
		issues[i] = is
	}
	for _, is := range issues {
		if note != "" {
			if _, _, err := c.AddComment(e.ctx, is.Ref, author, note); err != nil {
				return err
			}
		}
		p := patch
		if setWhere {
			a := replaceWhere(is.Agents, where)
			p.Agents = &a
		}
		if err := e.patchIssue(c, cf, is.Ref, p); err != nil {
			return err
		}
	}
	return nil
}

func commitNote(rev string) (string, error) {
	out, err := exec.Command("git", "log", "-1", "--format=%h %s", "--end-of-options", rev, "--").Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			err = errors.New(strings.TrimSpace(string(ee.Stderr)))
		}
		return "", fmt.Errorf("--commit %s: %w", rev, err)
	}
	return "fixed in " + strings.TrimSpace(string(out)), nil
}

// replaceWhere updates an existing "where:" line in agents, or prepends one.
func replaceWhere(agents, where string) string {
	line := "where: " + where
	lines := strings.Split(agents, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "where:") {
			lines[i] = line
			return strings.Join(lines, "\n")
		}
	}
	if strings.TrimSpace(agents) == "" {
		return line
	}
	return line + "\n" + agents
}

func (e *env) patchIssue(c *client.Client, cf *clientFlags, ref string, patch store.IssuePatch) error {
	is, raw, err := c.UpdateIssue(e.ctx, ref, patch)
	if err != nil {
		return err
	}
	if cf.json {
		e.printRaw(raw)
		return nil
	}
	fmt.Fprintf(e.stdout, "%s [%s] %s\n", is.Ref, is.Status, is.Title)
	return nil
}

func (e *env) printIssue(is, epic *store.Issue) {
	now := time.Now()
	st := is.Status
	if is.LeaseStale(now) {
		st += " (stale)"
	}
	e.printHeader(is.Ref, is.Title, st, is.CreatedAt, is.UpdatedAt)
	if is.LeaseOwner != "" && is.LeaseExpiresAt != nil {
		if is.LeaseStale(now) {
			fmt.Fprintf(e.stdout, "lease: %s (expired %s)\n", is.LeaseOwner, is.LeaseExpiresAt.Local().Format(timeFormat))
		} else {
			fmt.Fprintf(e.stdout, "lease: %s (until %s)\n", is.LeaseOwner, is.LeaseExpiresAt.Local().Format(timeFormat))
		}
	}
	if is.Kind == store.EpicKind {
		fmt.Fprintf(e.stdout, "kind: %s\n", is.Kind)
	}
	if len(is.Labels) > 0 {
		fmt.Fprintf(e.stdout, "labels: %s\n", strings.Join(is.Labels, ", "))
	}
	if is.Epic != "" {
		if epic != nil && epic.Title != "" {
			fmt.Fprintf(e.stdout, "epic: %s  %s\n", is.Epic, epic.Title)
		} else {
			fmt.Fprintf(e.stdout, "epic: %s\n", is.Epic)
		}
	}
	if is.Progress != nil {
		fmt.Fprintf(e.stdout, "progress: %s\n", progressText(is.Progress))
	}
	if is.Body != "" {
		fmt.Fprintf(e.stdout, "\n%s\n", is.Body)
	}
	if is.Agents != "" {
		fmt.Fprintf(e.stdout, "\n--- agents\n%s\n", is.Agents)
	}
	if len(is.Children) > 0 {
		fmt.Fprint(e.stdout, "\n--- children\n")
		tw := e.table()
		for _, c := range is.Children {
			fmt.Fprintf(tw, "%s\t%s\t%s\n", c.Ref, c.Status, oneLine(c.Title, 70))
		}
		_ = tw.Flush()
	}
	for _, c := range is.Comments {
		author := c.Author
		if author == "" {
			author = "anonymous"
		}
		fmt.Fprintf(e.stdout, "\n--- %s at %s\n%s\n", author, c.CreatedAt.Local().Format(timeFormat), c.Body)
	}
}

func kindsUsage() string { return strings.Join(store.IssueKinds, "|") }

func progressCell(p *store.Progress) string {
	if p == nil {
		return ""
	}
	return fmt.Sprintf("%d/%d", p.Done, p.Total)
}

func leaseCell(is *store.Issue, now time.Time) string {
	if is.LeaseOwner == "" || is.LeaseExpiresAt == nil {
		return ""
	}
	exp := is.LeaseExpiresAt.Local()
	ts := exp.Format(timeFormat)
	if exp.Year() == now.Local().Year() && exp.YearDay() == now.Local().YearDay() {
		ts = exp.Format("15:04")
	}
	if is.LeaseStale(now) {
		return fmt.Sprintf("%s (expired %s)", is.LeaseOwner, ts)
	}
	return fmt.Sprintf("%s (until %s)", is.LeaseOwner, ts)
}

func progressText(p *store.Progress) string {
	s := fmt.Sprintf("%d/%d done", p.Done, p.Total)
	if p.Closed > 0 {
		s += fmt.Sprintf(" (%d closed)", p.Closed)
	}
	return s
}

func splitList(s string) []string {
	out := []string{}
	for v := range strings.SplitSeq(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func (e *env) comment(args []string) error {
	fs, cf := newFlagSet("comment", e.stderr)
	fv := addFlags(fs, commentFlags())
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return usageErr(`usage: et comment REF "text" [--author NAME]`)
	}
	text, err := e.readArg(pos[1])
	if err != nil {
		return err
	}
	c, err := cf.client(e.ctx)
	if err != nil {
		return err
	}
	cm, raw, err := c.AddComment(e.ctx, pos[0], fv.str("author"), text)
	if err != nil {
		return err
	}
	if cf.json {
		e.printRaw(raw)
		return nil
	}
	fmt.Fprintf(e.stdout, "commented on %s (#%d)\n", strings.ToUpper(pos[0]), cm.ID)
	return nil
}
