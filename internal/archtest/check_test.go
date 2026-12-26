package archtest

import (
	"slices"
	"strings"
	"testing"
)

func TestCheckReportsAForbiddenImport(t *testing.T) {
	graph := map[string][]string{
		"internal/engine": {"internal/runner", "internal/jobs/store"},
	}
	rules := []rule{{from: []string{"internal/engine"}, mustNot: []string{"internal/runner"}, why: "wire types live in the contract"}}

	problems := check(graph, rules)

	if len(problems) != 1 || !strings.Contains(problems[0], "internal/engine imports internal/runner") || !strings.Contains(problems[0], "wire types live in the contract") {
		t.Fatalf("problems = %q, want one naming the import and the rule's reason", problems)
	}
}

func TestAMayOnlyRuleRejectsAnythingItDoesNotName(t *testing.T) {
	graph := map[string][]string{
		"internal/forge/github": {"internal/forge", "internal/jobs"},
		"internal/protocol":     {"internal/forge"},
	}
	rules := []rule{
		{from: []string{"internal/forge/github"}, mayOnly: []string{"internal/forge"}, why: "adapters import ports only"},
		{from: []string{"internal/protocol"}, why: "the contract imports nothing"},
	}

	problems := check(graph, rules)

	want := []string{"internal/forge/github imports internal/jobs", "internal/protocol imports internal/forge"}
	if len(problems) != len(want) {
		t.Fatalf("problems = %q, want %d", problems, len(want))
	}
	for i, w := range want {
		if !strings.Contains(problems[i], w) {
			t.Errorf("problems[%d] = %q, want it to name %q", i, problems[i], w)
		}
	}
}

func TestCheckReportsAnImportOnceWhenSeveralRulesForbidIt(t *testing.T) {
	graph := map[string][]string{"internal/engine": {"internal/runner"}}
	rules := []rule{
		{from: []string{"internal/engine"}, mustNot: []string{"internal/runner"}},
		{from: []string{"internal/..."}, mustNot: []string{"internal/runner"}},
	}

	if problems := check(graph, rules); len(problems) != 1 {
		t.Fatalf("problems = %q, want one", problems)
	}
}

func TestOnlyATestPackageImportsATestPackage(t *testing.T) {
	problems := checkTestPackages(map[string][]string{
		"internal/controlplane":           {"internal/engine", "internal/engine/enginetest"},
		"internal/controlplane/planetest": {"internal/controlplane", "internal/engine/enginetest"},
	})
	if len(problems) != 1 || !strings.HasPrefix(problems[0], "internal/controlplane imports internal/engine/enginetest") {
		t.Fatalf("problems = %q, want only the import of internal/controlplane", problems)
	}
}

func TestPatternsMatchAPackageOrEverythingBelowIt(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"internal/forge", "internal/forge", true},
		{"internal/forge", "internal/forge/github", false},
		{"internal/forge/github/...", "internal/forge/github", true},
		{"internal/forge/github/...", "internal/forge/github/internal/ghclient", true},
		{"internal/forge/github/...", "internal/forge/githubx", false},
		{"internal/...", "internal/cli", true},
		{"internal/...", "cmd/tsune", false},
	}
	for _, c := range cases {
		if got := matches(c.pattern, c.path); got != c.want {
			t.Errorf("matches(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
}

func TestARuleCanExemptPackagesItsPatternCovers(t *testing.T) {
	graph := map[string][]string{
		"cmd/tsune":        {"internal/cli"},
		"internal/cli":     {"internal/cli/sub"},
		"internal/cli/sub": nil,
		"internal/engine":  {"internal/cli"},
	}
	rules := []rule{{from: []string{"internal/..."}, except: []string{"internal/cli/..."}, mustNot: []string{"internal/cli/..."}}}

	problems := check(graph, rules)

	if len(problems) != 1 || !strings.Contains(problems[0], "internal/engine imports internal/cli") {
		t.Fatalf("problems = %q, want only the engine's import", problems)
	}
}

func TestTheTypesOfAJobImportNoSQL(t *testing.T) {
	got := checkLibraries(map[string][]string{
		"internal/jobs":        {"database/sql/driver", "errors"},
		"internal/jobs/record": {"database/sql", "time"},
		"internal/jobs/store":  {"database/sql"},
	}, sqlLibraries)
	want := []string{
		"internal/jobs imports database/sql/driver, which the dependency rule forbids: " + sqlLibraries.why,
		"internal/jobs/record imports database/sql, which the dependency rule forbids: " + sqlLibraries.why,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestOnlyTheMetricsAdaptersImportAMetricsLibrary(t *testing.T) {
	libraries := map[string][]string{
		"internal/engine":             {"context", "github.com/prometheus/client_golang/prometheus"},
		"internal/controlplane":       {"go.opentelemetry.io/otel/metric"},
		"internal/metrics/prometheus": {"github.com/prometheus/common/expfmt"},
		"internal/traces/otlp":        {"go.opentelemetry.io/proto/otlp/trace/v1"},
	}
	got := checkLibraries(libraries, metricsLibraries)
	want := []string{
		"internal/controlplane imports go.opentelemetry.io/otel/metric, which the dependency rule forbids: " + metricsLibraries.why,
		"internal/engine imports github.com/prometheus/client_golang/prometheus, which the dependency rule forbids: " + metricsLibraries.why,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestTheWordsForAJobKnowNoTerminalAndNoCommand(t *testing.T) {
	got := checkLibraries(map[string][]string{
		"internal/cli": {"github.com/mattn/go-isatty", "github.com/spf13/cobra"},
		"internal/jobwords": {
			"charm.land/bubbletea/v2", "github.com/charmbracelet/x/ansi", "github.com/mattn/go-isatty", "github.com/spf13/cobra",
			"golang.org/x/sys/unix", "golang.org/x/term", "golang.org/x/text/width", "google.golang.org/protobuf/reflect/protoreflect",
		},
	}, jobWordsLibraries)
	if len(got) != 7 || slices.ContainsFunc(got, func(problem string) bool {
		return !strings.HasPrefix(problem, "internal/jobwords imports ") || strings.Contains(problem, "protoreflect")
	}) {
		t.Errorf("got %q, want a problem for each library of a terminal or a command in internal/jobwords, and for nothing else", got)
	}
}

func TestAScreenKnowsOnlyTheWordsOfTheAPI(t *testing.T) {
	got := check(map[string][]string{
		"internal/tui": {
			"api/tsune/v1", "api/tsune/v1/tsunev1connect", "internal/cli", "internal/config", "internal/controlplane", "internal/database", "internal/jobs",
		},
		"internal/cli":          {"internal/tui"},
		"internal/controlplane": {"internal/tui"},
	}, rules)
	var forbidden []string
	for _, problem := range got {
		from, rest, _ := strings.Cut(problem, " imports ")
		to, _, _ := strings.Cut(rest, ",")
		forbidden = append(forbidden, from+" > "+to)
	}
	want := []string{
		"internal/controlplane > internal/tui",
		"internal/tui > api/tsune/v1/tsunev1connect",
		"internal/tui > internal/cli",
		"internal/tui > internal/config",
		"internal/tui > internal/controlplane",
		"internal/tui > internal/database",
		"internal/tui > internal/jobs",
	}
	if !slices.Equal(forbidden, want) {
		t.Errorf("got %q\nwant %q", forbidden, want)
	}
}

func TestOnlyTheScreensImportALibraryOfTheTerminal(t *testing.T) {
	got := checkLibraries(map[string][]string{
		"internal/cli":    {"charm.land/bubbletea/v2", "github.com/spf13/cobra"},
		"internal/tui":    {"charm.land/bubbletea/v2", "github.com/charmbracelet/x/ansi"},
		"internal/engine": {"github.com/charmbracelet/x/ansi"},
	}, terminalLibraries)
	want := []string{
		"internal/cli imports charm.land/bubbletea/v2, which the dependency rule forbids: " + terminalLibraries.why,
		"internal/engine imports github.com/charmbracelet/x/ansi, which the dependency rule forbids: " + terminalLibraries.why,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}
