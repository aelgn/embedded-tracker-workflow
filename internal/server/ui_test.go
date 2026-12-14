package server

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/bysse/embedded-tracker-workflow/internal/store"
)

func cssColours(t *testing.T, statuses []string, prefixes ...string) {
	t.Helper()
	css, err := uiFS.ReadFile("ui/style.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range statuses {
		if !strings.Contains(string(css), "--"+s+":") {
			t.Errorf("style.css has no --%s colour", s)
		}
		for _, p := range prefixes {
			if !regexp.MustCompile(regexp.QuoteMeta(p+s) + `\b`).Match(css) {
				t.Errorf("style.css has no %s%s rule", p, s)
			}
		}
	}
}

func jsStrings(t *testing.T, js []byte, name string) []string {
	t.Helper()
	m := regexp.MustCompile(`const ` + name + ` = \[([^\]]*)\];`).FindSubmatch(js)
	if m == nil {
		t.Fatalf("%s not found in app.js", name)
	}
	var got []string
	for _, q := range regexp.MustCompile(`"([^"]*)"`).FindAllSubmatch(m[1], -1) {
		got = append(got, string(q[1]))
	}
	return got
}

func jsModeLabelKeys(t *testing.T, js []byte, kind string) []string {
	t.Helper()
	block := regexp.MustCompile(`(?s)const MODE_LABELS = \{(.*?)\n\};`).FindSubmatch(js)
	if block == nil {
		t.Fatal("MODE_LABELS not found in app.js")
	}
	m := regexp.MustCompile(`\b` + regexp.QuoteMeta(kind) + `: \{([^}]*)\}`).FindSubmatch(block[1])
	if m == nil {
		t.Fatalf("MODE_LABELS.%s not found in app.js", kind)
	}
	return objectKeys(m[1])
}

func jsObjectKeys(t *testing.T, js []byte, name string) []string {
	t.Helper()
	m := regexp.MustCompile(`const ` + name + ` = \{([^}\n]*)\};`).FindSubmatch(js)
	if m == nil {
		t.Fatalf("%s not found in app.js", name)
	}
	return objectKeys(m[1])
}

func objectKeys(body []byte) []string {
	var got []string
	for _, k := range regexp.MustCompile(`(?:^|,)\s*(?:"([^"]*)"|(\w+)):`).FindAllSubmatch(body, -1) {
		got = append(got, string(k[1])+string(k[2]))
	}
	slices.Sort(got)
	return got
}

func TestUIStatuses(t *testing.T) {
	js, err := uiFS.ReadFile("ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if got := jsStrings(t, js, "STATUSES"); !slices.Equal(got, store.Statuses) {
		t.Errorf("app.js STATUSES = %q, store.Statuses = %q", got, store.Statuses)
	}
	if got := jsStrings(t, js, "ACTIVE_STATUSES"); !slices.Equal(got, store.ActiveStatuses) {
		t.Errorf("app.js ACTIVE_STATUSES = %q, store.ActiveStatuses = %q", got, store.ActiveStatuses)
	}
	cssColours(t, store.Statuses, ".chip.", ".badge.", "select.", ".card.")
}

func TestUIProjectSettings(t *testing.T) {
	js, err := uiFS.ReadFile("ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if got := jsStrings(t, js, "GLOSSARY_MODES"); !slices.Equal(got, store.GlossaryModes) {
		t.Errorf("app.js GLOSSARY_MODES = %q, store.GlossaryModes = %q", got, store.GlossaryModes)
	}
	if got := jsStrings(t, js, "ADR_MODES"); !slices.Equal(got, store.ADRModes) {
		t.Errorf("app.js ADR_MODES = %q, store.ADRModes = %q", got, store.ADRModes)
	}
	for kind, modes := range map[string][]string{"glossary": store.GlossaryModes, "adrs": store.ADRModes} {
		want := append([]string{""}, modes...)
		slices.Sort(want)
		if got := jsModeLabelKeys(t, js, kind); !slices.Equal(got, want) {
			t.Errorf("app.js MODE_LABELS.%s keys = %q, want %q", kind, got, want)
		}
	}
	if got := jsStrings(t, js, "ADR_STATUSES"); !slices.Equal(got, store.ADRStatuses) {
		t.Errorf("app.js ADR_STATUSES = %q, store.ADRStatuses = %q", got, store.ADRStatuses)
	}
	if got := jsStrings(t, js, "PROJECT_KINDS"); !slices.Equal(got, store.ProjectKinds) {
		t.Errorf("app.js PROJECT_KINDS = %q, store.ProjectKinds = %q", got, store.ProjectKinds)
	}
	kinds := slices.Sorted(slices.Values(store.ProjectKinds))
	if got := jsObjectKeys(t, js, "KIND_LABELS"); !slices.Equal(got, kinds) {
		t.Errorf("app.js KIND_LABELS keys = %q, want %q", got, kinds)
	}
	cssColours(t, store.ADRStatuses, ".badge.", "select.")
}

func TestUIIssueKinds(t *testing.T) {
	js, err := uiFS.ReadFile("ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	if got := jsStrings(t, js, "ISSUE_KINDS"); !slices.Equal(got, store.IssueKinds) {
		t.Errorf("app.js ISSUE_KINDS = %q, store.IssueKinds = %q", got, store.IssueKinds)
	}
}

func TestUINoHTMLParsing(t *testing.T) {
	js, err := uiFS.ReadFile("ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "DOMParser"} {
		if strings.Contains(string(js), s) {
			t.Errorf("app.js uses %s", s)
		}
	}
}

func TestUIDeleteProject(t *testing.T) {
	html, err := uiFS.ReadFile("ui/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`id="delete-project"`, `id="delete-form"`, `<button type="submit" class="danger" disabled>Delete</button>`} {
		if !strings.Contains(string(html), s) {
			t.Errorf("index.html lacks %s", s)
		}
	}
	js, err := uiFS.ReadFile("ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"if (!keyTyped()) return;", "`/projects/${key}?force=1`"} {
		if !strings.Contains(string(js), s) {
			t.Errorf("app.js lacks %s", s)
		}
	}
}

func TestUIEditIssue(t *testing.T) {
	html, err := uiFS.ReadFile("ui/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`id="issue-edit-button"`, `id="issue-title-field" class="title-field" form="issue-edit"`, `<form id="issue-edit"`, `id="issue-edit-cancel"`} {
		if !strings.Contains(string(html), s) {
			t.Errorf("index.html lacks %s", s)
		}
	}
	js, err := uiFS.ReadFile("ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		"if (!title) {",
		"if (title !== state.editLoaded.title) patch.title = title;",
		"if (e.target.body.value !== state.editLoaded.body) patch.body",
	} {
		if !strings.Contains(string(js), s) {
			t.Errorf("app.js lacks %s", s)
		}
	}
	if regexp.MustCompile(`\.agents\b|\bagents:`).Match(js) {
		t.Error("app.js reads or sends the agents field, which the web UI never shows")
	}
}

func TestUINewIssueKind(t *testing.T) {
	html, err := uiFS.ReadFile("ui/index.html")
	if err != nil {
		t.Fatal(err)
	}
	form := regexp.MustCompile(`(?s)<form id="new-issue".*?</form>`).Find(html)
	if !strings.Contains(string(form), `<select name="kind"`) {
		t.Error(`index.html's new-issue form lacks <select name="kind"`)
	}
	js, err := uiFS.ReadFile("ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		`$("new-issue").kind.append(...ISSUE_KINDS.map(`,
		"...(isEpicProject(state.project) ? {} : { kind: f.kind.value }),",
		`$("new-issue").kind.hidden = isEpicProject(state.project);`,
	} {
		if !strings.Contains(string(js), s) {
			t.Errorf("app.js lacks %s", s)
		}
	}
}

func TestUIVersion(t *testing.T) {
	html, err := uiFS.ReadFile("ui/index.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`id="version"`, `id="update-link"`, `target="_blank"`, `rel="noopener"`} {
		if !strings.Contains(string(html), s) {
			t.Errorf("index.html lacks %s", s)
		}
	}
	js, err := uiFS.ReadFile("ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`api("GET", "/healthz")`, "loadDetail(), loadVersion()]", `$("update-link")`, "u.available"} {
		if !strings.Contains(string(js), s) {
			t.Errorf("app.js lacks %s", s)
		}
	}
}

func TestUIEpicHoverHighlight(t *testing.T) {
	js, err := uiFS.ReadFile("ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		`"data-epic": i.epic`,
		`li.classList.toggle("epic-match", Boolean(ref) && li.dataset.epic === ref)`,
		`$("issues").addEventListener("mouseover"`,
		`$("issues").addEventListener("mouseleave"`,
		"markEpicHighlight();",
	} {
		if !strings.Contains(string(js), s) {
			t.Errorf("app.js lacks %s", s)
		}
	}
	css, err := uiFS.ReadFile("ui/style.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		".issues li.epic-match > a:not(.card)",
		".issues li.epic-match > a.card",
	} {
		if !strings.Contains(string(css), s) {
			t.Errorf("style.css lacks %s", s)
		}
	}
}
