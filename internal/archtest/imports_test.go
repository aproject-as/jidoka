package archtest

import (
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const module = "github.com/LeonBerner/tsune/"

var shared = []string{
	"api/runner/v1",
	"internal/forge",
	"internal/githubapp",
	"internal/ship",
	"internal/database/dsn",
	"internal/platform/mask",
	"internal/platform/redirect",
	"internal/step/contract",
	"internal/strictyaml",
}

const runnerSDK = "api/runner/sdk"

var runnerSide = []string{
	"internal/runner/...",
	"internal/agentrunner/...",
	"internal/dockerrunner/...",
	"internal/kuberunner/...",
	"internal/runnerconfig",
	"internal/sandbox/...",
	"internal/forgeauth/...",
	"internal/egress/...",
	"internal/harness",
}

var cores = []string{
	"internal/jobs",
	"internal/runs",
}

var controlPlane = []string{
	"internal/jobs",
	"internal/runs",
	"internal/controlplane/...",
	"internal/apicall",
	"internal/engine/...",
	"internal/database/...",
	"internal/identity/...",
	"internal/fleet/...",
	"internal/jobs/store/...",
	"internal/jobs/record",
	"internal/jobs/access",
	"internal/insights/...",
	"internal/orchestrator",
	"internal/sources/...",
	"internal/factory/...",
	"internal/triggers/...",
	"internal/traces/...",
}

var adapters = []string{
	"internal/forge/github/...",
	"internal/forge/forgejo/...",
}

// rules is the dependency rule from docs/adr/0032-modules-around-one-job-core.md,
// in the packages that exist today.
// A package two rules cover is reported under the first.
var rules = []rule{
	{
		from:    []string{"api/..."},
		mayOnly: []string{"api/..."},
		why:     "the contract depends on nothing else in Tsune",
	},
	{
		from:    []string{runnerSDK, "api/runner/conformance"},
		mayOnly: []string{"api/runner/v1"},
		why:     "a runner in Go, or a check of one, needs only the runner protocol",
	},
	{
		from:    []string{runnerSDK + "/example"},
		mayOnly: []string{"api/runner/v1", runnerSDK},
		why:     "the example runner shows what a runner outside Tsune needs: the protocol and the SDK",
	},
	{
		from: []string{"api/tsune/revision"},
		why:  "any client in Go can compare revisions, with or without the rest of the API",
	},
	{
		from: []string{"web"},
		why:  "it holds the files of the web app and nothing else",
	},
	{
		from:    []string{"cmd/...", "internal/..."},
		except:  []string{"internal/controlplane"},
		mustNot: []string{"web"},
		why:     "only the control plane serves the web app",
	},
	{
		from: []string{"internal/forge", "internal/tracker", "internal/metrics"},
		why:  "a port depends on nothing else in Tsune",
	},
	{
		from: []string{"internal/database/dsn", "internal/egress/...", "internal/platform/...", "internal/sandbox/...", "internal/strictyaml", "internal/triggers/...", "internal/updater/..."},
		why:  "a building block stands alone, so another project could use it as it is (docs/adr/0035)",
	},
	{
		from:    []string{"internal/tracker/trackertest"},
		mayOnly: []string{"internal/tracker"},
		why:     "the checks of the Tracker port know only the port, so every adapter can run them",
	},
	{
		from:    []string{"internal/metrics/prometheus"},
		mayOnly: []string{"internal/metrics"},
		why:     "the metrics adapter implements the metrics port and knows no module",
	},
	{
		from:    []string{"internal/...", "cmd/..."},
		except:  []string{"internal/controlplane", "internal/metrics/..."},
		mustNot: []string{"internal/metrics/prometheus"},
		why:     "a module records through the metrics port, and only the control plane, which serves the metrics listener, picks the adapter",
	},
	{
		from:    []string{"internal/...", "cmd/..."},
		except:  []string{"internal/cli/...", "internal/controlplane/..."},
		mustNot: []string{"internal/config"},
		why:     "settings come in as values, so only the code that reads or connects them knows config.yaml (docs/adr/0035)",
	},
	{
		from:    []string{"internal/...", "cmd/..."},
		except:  []string{"internal/cli/..."},
		mustNot: []string{"internal/runnerconfig"},
		why:     "settings come in as values, so only the commands read runner.yaml (docs/adr/0035)",
	},
	{
		from:    []string{"internal/config"},
		mayOnly: []string{"internal/database/dsn", "internal/factory", "internal/forge", "internal/step/contract", "internal/strictyaml"},
		why:     "config.yaml has the settings of the modules, so its reader knows their types and no module knows it",
	},
	{
		from:    []string{"internal/step/contract"},
		mayOnly: []string{"api/runner/v1"},
		why:     "a step and the control plane share this kernel, so it knows only the words that cross the wire",
	},
	{
		from:    shared,
		mayOnly: shared,
		why:     "the shared kernel builds only on itself",
	},
	{
		from:    adapters,
		mayOnly: append([]string{"internal/forge/...", "internal/tracker/..."}, shared...),
		why:     "an adapter implements a port and never reaches into application code",
	},
	{
		from:    []string{"internal/forge/labeltracker"},
		mayOnly: []string{"internal/forge", "internal/tracker"},
		why:     "the label tracker implements the Tracker port on a forge's issues, through a port of its own that each adapter fills",
	},
	{
		from:    runnerSide,
		mayOnly: append(append([]string{runnerSDK}, runnerSide...), shared...),
		why:     "runners share only the shared kernel with the control plane",
	},
	{
		from:    cores,
		mayOnly: append([]string{"api/runner/v1", "api/events/v1"}, cores...),
		why:     "a lifecycle is pure: it reads the contract and other lifecycles, and nothing that does I/O",
	},
	{
		from:    []string{"internal/database/..."},
		mayOnly: append([]string{"internal/database/..."}, shared...),
		why:     "the database is plumbing: it opens and migrates, and knows no module",
	},
	{
		from:    []string{"internal/identity/..."},
		mayOnly: append([]string{"internal/database/...", "internal/identity/..."}, shared...),
		why:     "identity owns its tables and reaches another module only through an interface it defines",
	},
	{
		from:    []string{"internal/fleet/..."},
		mayOnly: append([]string{"internal/database/...", "internal/fleet/..."}, shared...),
		why:     "fleet owns the runners table and reaches run data only through an interface it defines",
	},
	{
		from:    []string{"internal/factory/..."},
		mayOnly: append([]string{"internal/database/...", "internal/factory/...", "internal/tracker", "internal/triggers/...", "examples", "skills"}, shared...),
		why:     "the factory owns the automations, projects and factory_snapshots tables and reaches run data only through an interface it defines; examples and skills only embed the files it ships",
	},
	{
		from:    []string{"internal/jobs/record"},
		mayOnly: append([]string{"api/runner/v1", "internal/step/contract"}, cores...),
		why:     "the types of a job and its runs know the rules and the contract, and no store, so code that uses a job needs no SQL",
	},
	{
		from:    []string{"internal/jobs/store/..."},
		mayOnly: append(append([]string{"api/events/v1", "internal/database/...", "internal/jobs/record", "internal/jobs/store/..."}, shared...), cores...),
		why:     "the jobs store owns the tables of jobs and runs, records what the lifecycles decide and never decides itself",
	},
	{
		from:    []string{"internal/jobs/access"},
		mayOnly: []string{"internal/forge", "internal/jobs"},
		why:     "the permission check asks the forge through its port and the team through an interface of its own, so every path that makes Tsune act can use it",
	},
	{
		from:    []string{"internal/orchestrator"},
		mayOnly: []string{"internal/jobs", "internal/jobs/record"},
		why:     "the orchestrator port names the job types it passes and nothing else, so a durable engine can implement it without reaching into the modules that call it",
	},
	{
		from:    []string{"internal/insights/..."},
		mayOnly: append(append([]string{"internal/insights/...", "internal/jobs/record", "internal/jobs/store/..."}, shared...), cores...),
		why:     "insights owns no table: it reads facts from the jobs store and joins them itself, so it holds no SQL and never imports the database",
	},

	{
		from:    []string{"internal/traces/..."},
		mayOnly: []string{"api/...", "internal/traces/..."},
		why:     "traces turn facts into spans and know no module: the control plane reads the stores and hands the facts to it",
	},
	{
		from:    []string{"internal/apicall"},
		mayOnly: []string{"internal/engine", "internal/factory", "internal/fleet", "internal/identity", "internal/jobs", "internal/jobs/access", "internal/jobs/record", "internal/sources"},
		why:     "a handler of a feature uses it and may not import the server, so it knows the errors and the access rules of the core, and no handler",
	},
	{
		from:    controlPlane,
		mustNot: append([]string{runnerSDK + "/..."}, runnerSide...),
		why:     "the control plane shares only the shared kernel with runners",
	},
	{
		from:    []string{"internal/engine/...", "internal/sources/...", "internal/factory/...", "internal/triggers/..."},
		mustNot: []string{"internal/controlplane/...", "internal/apicall"},
		why:     "the domain does not depend on its transport",
	},
	{
		from:    []string{"internal/jobclient"},
		mayOnly: []string{"api/tsune/v1/..."},
		why:     "what the clients share knows only the contract of the API, so each of them can use it",
	},
	{
		from:    []string{"internal/jobwords"},
		mayOnly: []string{"api/tsune/v1"},
		why:     "the words for a job know only the API, so each client can use them",
	},
	{
		from:    []string{"internal/..."},
		except:  []string{"internal/cli/..."},
		mustNot: []string{"internal/cli/..."},
		why:     "only cmd/tsune wires the commands together",
	},
	{
		from:    []string{"internal/tui/..."},
		mayOnly: []string{"api/tsune/v1", "internal/tui/..."},
		why:     "a screen knows the words of the API and gets its calls through a port, so the command finds the server, the token and the settings",
	},
	{
		from:    []string{"internal/...", "cmd/..."},
		except:  []string{"internal/cli", "internal/tui/..."},
		mustNot: []string{"internal/tui/..."},
		why:     "only the command starts the terminal interface",
	},
}

func TestImportsFollowTheDependencyRule(t *testing.T) {
	graph, libraries := importGraph(t)
	for _, problem := range check(graph, rules) {
		t.Error(problem)
	}
	for _, problem := range checkTestPackages(graph) {
		t.Error(problem)
	}
	for _, rule := range []libraryRule{metricsLibraries, sqlLibraries, jobWordsLibraries, terminalLibraries} {
		for _, problem := range checkLibraries(libraries, rule) {
			t.Error(problem)
		}
	}
}

var screenLibraries = []string{"charm.land/", "github.com/charmbracelet/"}

var jobWordsLibraries = libraryRule{
	from:      []string{"internal/jobwords"},
	libraries: append([]string{"github.com/mattn/go-isatty", "github.com/spf13/cobra", "golang.org/x/sys/", "golang.org/x/term", "golang.org/x/text/width"}, screenLibraries...),
	why:       "the words for a job know no terminal and no command, so each client can use them",
}

var sqlLibraries = libraryRule{
	from:      []string{"internal/jobs", "internal/jobs/record", "internal/orchestrator", "internal/runs"},
	libraries: []string{"database/sql", "github.com/jackc/pgx/", "modernc.org/sqlite"},
	why:       "the rules, the types of a job and the port that starts jobs know no SQL, so only a store does",
}

func TestTheCoreReachesNothingOutsideIt(t *testing.T) {
	for _, test := range []struct {
		list    []string
		reaches string
		mustNot []string
		why     string
	}{
		{
			list:    []string{"internal/engine/..."},
			reaches: "internal/jobs/record",
			mustNot: []string{"internal/jobs/store/..."},
			why:     "the engine names what it needs of a store in a port, engine.Store, and the jobs store fills it (docs/adr/0035)",
		},
		{
			list:    []string{"-test", "internal/engine/example"},
			reaches: "internal/jobs/store",
			mustNot: []string{"internal/apicall", "internal/cli/...", "internal/config", "internal/controlplane/...", "internal/identity/...", "internal/insights/...", "internal/sources/..."},
			why:     "another program can use the core without the control plane",
		},
	} {
		reached := dependencies(t, test.list...)
		if !slices.Contains(reached, test.reaches) {
			t.Errorf("%s does not reach %s, which means the listing is wrong", test.list, test.reaches)
		}
		for _, path := range reached {
			if matchesAny(test.mustNot, path) {
				t.Errorf("%s reaches %s, which the dependency rule forbids: %s", test.list, path, test.why)
			}
		}
	}
}

func dependencies(t *testing.T, list ...string) []string {
	t.Helper()
	arguments := []string{"list", "-deps"}
	for _, argument := range list {
		if !strings.HasPrefix(argument, "-") {
			argument = module + argument
		}
		arguments = append(arguments, argument)
	}
	command := exec.Command("go", arguments...)
	command.Dir = "../.."
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, output)
	}
	var paths []string
	for line := range strings.Lines(string(output)) {
		// With -test, go list writes "path [path.test]" for a package that it builds again.
		path, _, _ := strings.Cut(strings.TrimSpace(line), " ")
		if local, ok := strings.CutPrefix(path, module); ok {
			paths = append(paths, local)
		}
	}
	return paths
}

var metricsLibraries = libraryRule{
	libraries: []string{"github.com/prometheus/", "go.opentelemetry.io/otel/metric", "go.opentelemetry.io/otel/sdk/metric"},
	only:      []string{"internal/metrics/..."},
	why:       "a module records through the metrics port, and only its adapters may use a metrics library",
}

var terminalLibraries = libraryRule{
	libraries: screenLibraries,
	only:      []string{"internal/tui/..."},
	why:       "only the screens know the library that draws them",
}

func importGraph(t *testing.T) (graph, libraries map[string][]string) {
	t.Helper()
	command := exec.Command("go", "list", "-json=ImportPath,Imports", module+"...")
	command.Dir = "../.."
	output, err := command.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			t.Fatalf("go list: %v\n%s", err, exitErr.Stderr)
		}
		t.Fatalf("go list: %v", err)
	}
	graph, libraries = map[string][]string{}, map[string][]string{}
	decoder := json.NewDecoder(strings.NewReader(string(output)))
	for {
		var listed struct {
			ImportPath string
			Imports    []string
		}
		if err := decoder.Decode(&listed); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("read go list output: %v", err)
		}
		path := strings.TrimPrefix(listed.ImportPath, module)
		graph[path] = nil
		for _, imported := range listed.Imports {
			if local, ok := strings.CutPrefix(imported, module); ok {
				graph[path] = append(graph[path], local)
			} else {
				libraries[path] = append(libraries[path], imported)
			}
		}
	}
	if len(graph) < 10 {
		t.Fatalf("go list found %d packages, which means it did not list the module", len(graph))
	}
	return graph, libraries
}
