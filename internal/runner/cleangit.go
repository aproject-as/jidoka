package runner

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

const maxHistoryBytes = 256 << 20

var errOtherChange = errors.New("the saved change does not give the commits and files that the gate saved")

// cleanGit borrows only the objects of the workspace, so no setting, attribute,
// ref or replacement that a step left can change what git answers.
type cleanGit struct {
	workspaceGit
	directory string
	hash      func() hash.Hash
	emptyTree string
}

var cleanGitSettings = [][2]string{
	{"core.attributesFile", os.DevNull},
	{"core.commitGraph", "false"},
	// git init sets these two for the file system of the host.
	{"core.ignoreCase", "false"},
	{"core.precomposeUnicode", "false"},
}

// openCleanGit writes new objects into the workspace only with keep.
func openCleanGit(ctx context.Context, git workspaceGit, remote gateOrigin, keep bool) (clean cleanGit, remove func(), err error) {
	answer, err := git.output(ctx, "rev-parse", "--path-format=absolute", "--show-object-format", "--git-path", "objects", "--git-path", "shallow")
	if err != nil {
		return cleanGit{}, nil, err
	}
	paths := strings.Split(answer, "\n")
	if len(paths) != 3 {
		return cleanGit{}, nil, errors.New("read where the workspace keeps its git objects")
	}
	format, objects, shallow := paths[0], paths[1], paths[2]
	clean = cleanGit{hash: sha1.New}
	if format == "sha256" {
		clean.hash = sha256.New
	}
	clean.emptyTree = clean.id("tree", "")
	directory, err := os.MkdirTemp(git.tempDir(), "tsune-checkpoint-*")
	if err != nil {
		return cleanGit{}, nil, err
	}
	clean.directory = directory
	discard := func() { _ = os.RemoveAll(directory) }
	defer func() {
		if err != nil {
			discard()
		}
	}()
	// Git writes there as the steps' user.
	if err := Chown(clean.directory, git.user); err != nil {
		return cleanGit{}, nil, err
	}
	settings := slices.DeleteFunc(slices.Clone(staticGitOverrides), func(setting [2]string) bool { return setting[0] == "diff.ignoreSubmodules" })
	clean.workspaceGit = workspaceGit{
		dir: clean.directory, env: git.env, sandbox: git.sandbox, user: git.user,
		config: slices.Concat(settings, cleanGitSettings, remote.settings()),
	}
	if err := clean.run(ctx, nil, "init", "--quiet", "--bare", "--template=", "--object-format="+format, clean.directory); err != nil {
		return cleanGit{}, nil, err
	}
	clean.workspaceGit = clean.withEnv(
		"GIT_DIR="+clean.directory,
		"GIT_INDEX_FILE="+filepath.Join(clean.directory, "index"),
		"GIT_SHALLOW_FILE="+shallow,
		"GIT_ATTR_NOSYSTEM=1",
		"HOME="+clean.directory,
		"XDG_CONFIG_HOME="+clean.directory,
	)
	if keep {
		clean.workspaceGit = clean.withEnv("GIT_OBJECT_DIRECTORY=" + objects)
	} else {
		clean.workspaceGit = clean.withEnv("GIT_ALTERNATE_OBJECT_DIRECTORIES=" + strconv.Quote(objects))
	}
	return clean, discard, nil
}

// deepen gets the history that a shallow clone left out, and the workspace stays
// shallow.
func (c cleanGit) deepen(ctx context.Context, workspace string) (cleanGit, error) {
	shallow := filepath.Join(c.directory, "shallow")
	if err := copyFromWorkspace(workspace, ".git/shallow", shallow); err != nil {
		return cleanGit{}, err
	}
	if err := Chown(shallow, c.user); err != nil {
		return cleanGit{}, err
	}
	c.workspaceGit = c.withEnv("GIT_SHALLOW_FILE=" + shallow)
	if err := c.run(ctx, nil, "fetch", "--quiet", "--no-tags", "--upload-pack=git-upload-pack", "--unshallow", "origin", "+refs/heads/*:refs/remotes/origin/*"); err != nil {
		return cleanGit{}, fmt.Errorf("fetch the history that the shallow clone left out: %w", err)
	}
	return c, nil
}

func (c cleanGit) id(kind, body string) string {
	sum := c.hash()
	fmt.Fprintf(sum, "%s %d\x00%s", kind, len(body), body)
	return hex.EncodeToString(sum.Sum(nil))
}

func (c cleanGit) lines(ctx context.Context, input string, args ...string) ([]string, error) {
	var stdout bytes.Buffer
	if err := c.runCommand(ctx, []byte(input), &stdout, args...); err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n"), nil
}

type commitObject struct {
	sha, raw, tree string
	parents        []string
}

func readCommitObject(sha, raw string) (commitObject, error) {
	commit := commitObject{sha: sha, raw: raw}
	headers, _, _ := strings.Cut(raw, "\n\n")
	for index, line := range strings.Split(headers, "\n") {
		name, value, _ := strings.Cut(line, " ")
		switch {
		case index == 0 && name == "tree":
			commit.tree = value
		case index == len(commit.parents)+1 && name == "parent":
			commit.parents = append(commit.parents, value)
		}
	}
	for _, id := range append([]string{commit.tree}, commit.parents...) {
		if len(id) != len(sha) || !validGitSHA.MatchString(id) {
			return commitObject{}, fmt.Errorf("commit %s is not valid", sha)
		}
	}
	return commit, nil
}

// commits checks each ID itself, because git trusts the packs that a step wrote.
func (c cleanGit) commits(ctx context.Context, ids []string, limit int) ([]commitObject, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var stdout bytes.Buffer
	limited := &LimitedWriter{Writer: &stdout, Remaining: limit}
	err := c.runCommand(ctx, []byte(strings.Join(ids, "\n")+"\n"), limited, "cat-file", "--batch")
	if limited.Exceeded {
		return nil, errCheckpointTooLarge
	}
	if err != nil {
		return nil, err
	}
	found := make([]commitObject, 0, len(ids))
	rest := stdout.String()
	for _, id := range ids {
		header, body, _ := strings.Cut(rest, "\n")
		size, err := strconv.Atoi(strings.TrimPrefix(header, id+" commit "))
		if err != nil || size < 0 || size >= len(body) {
			return nil, fmt.Errorf("read commit %s: git answered %q", id, header)
		}
		if rest = body[size+1:]; c.id("commit", body[:size]) != id {
			return nil, fmt.Errorf("read commit %s: its content has another ID", id)
		}
		commit, err := readCommitObject(id, body[:size])
		if err != nil {
			return nil, err
		}
		found = append(found, commit)
	}
	return found, nil
}

// since gives the commits of head that no base has, parents first.
func (c cleanGit) since(ctx context.Context, head string, bases []string) ([]commitObject, error) {
	args := append([]string{"rev-list", "--topo-order", "--reverse", head, "--not"}, bases...)
	listed, err := c.outputLimited(ctx, runnerv1.MaxPatchBytes, args...)
	if err != nil {
		return nil, err
	}
	commits, err := c.commits(ctx, strings.Fields(string(listed)), runnerv1.MaxPatchBytes)
	if err != nil {
		return nil, err
	}
	for _, sha := range outsideParents(commits, head) {
		if err := c.onBase(ctx, sha, bases); err != nil {
			return nil, err
		}
	}
	return commits, nil
}

// outsideParents are the commits that the change builds on and does not show.
func outsideParents(commits []commitObject, head string) []string {
	listed := map[string]bool{}
	for _, commit := range commits {
		listed[commit.sha] = true
	}
	var outside []string
	add := func(sha string) {
		if !listed[sha] && !slices.Contains(outside, sha) {
			outside = append(outside, sha)
		}
	}
	add(head)
	for _, commit := range commits {
		for _, parent := range commit.parents {
			add(parent)
		}
	}
	return outside
}

func (c cleanGit) onBase(ctx context.Context, sha string, bases []string) error {
	if slices.Contains(bases, sha) {
		return nil
	}
	for _, base := range bases {
		listed, err := c.output(ctx, "rev-list", "--ancestry-path", base, "^"+sha)
		if err != nil {
			continue
		}
		path, err := c.commits(ctx, strings.Fields(listed), maxHistoryBytes)
		if err != nil {
			return err
		}
		parents := map[string][]string{}
		for _, commit := range path {
			parents[commit.sha] = commit.parents
		}
		seen := map[string]bool{}
		for next := []string{base}; len(next) > 0; next = next[1:] {
			if next[0] == sha {
				return nil
			}
			if !seen[next[0]] {
				seen[next[0]] = true
				next = append(next, parents[next[0]]...)
			}
		}
	}
	return &unknownParentError{sha}
}

// branchWith gives the name of the base branch when the tip that the checkout
// noted has this commit.
func (c cleanGit) branchWith(ctx context.Context, sha string, base *gateBase) (string, error) {
	if base.branch == "" || len(base.commits) == 0 {
		return "", nil
	}
	err := c.onBase(ctx, sha, base.commits[:1])
	if unknown := (*unknownParentError)(nil); errors.As(err, &unknown) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return base.branch, nil
}

// workStart gives nil when the work has the tip of its base branch.
func (c cleanGit) workStart(ctx context.Context, commits []commitObject, head string, base *gateBase) (*runnerv1.WorkStart, error) {
	if len(base.commits) == 0 {
		return nil, nil
	}
	tip, outside := base.commits[0], outsideParents(commits, head)
	switch {
	case slices.Contains(outside, tip):
		return nil, nil
	case len(outside) == 0:
		return &runnerv1.WorkStart{BaseBranch: base.branch}, nil
	}
	listed, err := c.output(ctx, append([]string{"rev-list", "--parents", tip, "--not"}, outside...)...)
	if err != nil {
		return nil, err
	}
	if listed == "" {
		return nil, c.onBase(ctx, tip, outside)
	}
	var missing []string
	parents := 0
	for line := range strings.SplitSeq(listed, "\n") {
		ids := strings.Fields(line)
		missing, parents = append(missing, ids[0]), parents+len(ids)-1
	}
	read, err := c.commits(ctx, missing, maxHistoryBytes)
	if err != nil {
		return nil, err
	}
	behind := len(read)
	for _, commit := range read {
		parents -= len(commit.parents)
	}
	// Git hides the parents that a shallow clone left out, so the list is not whole.
	if parents != 0 {
		behind = 0
	}
	start, err := c.output(ctx, append([]string{"rev-list", "--topo-order", "--max-count=1"}, outside...)...)
	if err != nil {
		return nil, err
	}
	return &runnerv1.WorkStart{BaseBranch: base.branch, SHA: start, Behind: behind}, nil
}

type unknownParentError struct{ sha string }

func (e *unknownParentError) Error() string {
	return fmt.Sprintf("the job builds on commit %s, which is not on the base branch as the checkout found it", e.sha)
}

// known has the trees that the caller already checked.
func (c cleanGit) parentTrees(ctx context.Context, commit commitObject, known map[string]string) ([]string, error) {
	if len(commit.parents) == 0 {
		return []string{c.emptyTree}, nil
	}
	trees := make([]string, len(commit.parents))
	for index, parent := range commit.parents {
		var err error
		if trees[index], err = c.treeOf(ctx, parent, known); err != nil {
			return nil, err
		}
	}
	return trees, nil
}

func (c cleanGit) treeOf(ctx context.Context, sha string, known map[string]string) (string, error) {
	if tree := known[sha]; tree != "" {
		return tree, nil
	}
	return c.output(ctx, "rev-parse", "--verify", sha+"^{tree}")
}

// diffs gives the change between the two trees of each pair, in the form that
// git apply reads.
func (c cleanGit) diffs(ctx context.Context, pairs [][2]string, limit int, format ...string) ([]string, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	var input strings.Builder
	for _, pair := range pairs {
		input.WriteString(pair[0] + " " + pair[1] + "\n")
	}
	var stdout bytes.Buffer
	limited := &LimitedWriter{Writer: &stdout, Remaining: limit + input.Len()}
	args := append([]string{"diff-tree", "--stdin", "-r", "--no-color", "--ignore-submodules=none"}, format...)
	err := c.runCommand(ctx, []byte(input.String()), limited, args...)
	if limited.Exceeded {
		return nil, errCheckpointTooLarge
	}
	if err != nil {
		return nil, err
	}
	diffs := make([]string, len(pairs))
	rest, found := strings.CutPrefix(stdout.String(), strings.Join(pairs[0][:], " ")+"\n")
	for index := range pairs {
		if !found {
			return nil, errors.New("git diff-tree left out a change")
		}
		if index == len(pairs)-1 {
			diffs[index] = rest
			break
		}
		// No line of a diff can read like a line of two IDs.
		header := strings.Join(pairs[index+1][:], " ") + "\n"
		if rest, found = strings.CutPrefix(rest, header); found {
			continue
		}
		var diff string
		diff, rest, found = strings.Cut(rest, "\n"+header)
		diffs[index] = diff + "\n"
	}
	return diffs, nil
}

var patchFormat = []string{
	"-p", "-M", "--binary", "--full-index", "--unified=3", "--inter-hunk-context=0", "--diff-algorithm=myers", "--no-indent-heuristic",
	"--no-ext-diff", "--no-textconv", "--submodule=short", "--src-prefix=a/", "--dst-prefix=b/",
}

// rebuild makes the commits and the last tree from only what the gate shows, and
// refuses any other Git ID or file.
func (c cleanGit) rebuild(ctx context.Context, change contract.Change, head, tree string) error {
	index, trees := "", map[string]string{}
	apply := func(from, diff string) (string, error) {
		if diff == "" {
			return from, nil
		}
		if index != from {
			if err := c.run(ctx, nil, "read-tree", from); err != nil {
				return "", err
			}
		}
		if err := c.run(ctx, []byte(diff), "apply", "--cached", "--whitespace=nowarn"); err != nil {
			return "", err
		}
		var err error
		index, err = c.output(ctx, "write-tree", "--missing-ok")
		return index, err
	}
	var pairs [][2]string
	var shown [][]contract.FileChange
	for _, saved := range change.Commits {
		if c.id("commit", saved.Object) != saved.SHA {
			return errOtherChange
		}
		commit, err := readCommitObject(saved.SHA, saved.Object)
		if err != nil {
			return err
		}
		from, err := c.parentTrees(ctx, commit, trees)
		if err != nil {
			return err
		}
		against := saved.AgainstParents()
		if len(against) != len(from) {
			return fmt.Errorf("%w: the parents of commit %s", errOtherChange, saved.SHA)
		}
		for index, parent := range against {
			if len(against) > 1 && parent.SHA != commit.parents[index] {
				return fmt.Errorf("%w: the parents of commit %s", errOtherChange, saved.SHA)
			}
			made, err := apply(from[index], parent.Diff)
			if err != nil {
				return fmt.Errorf("apply commit %s: %w", saved.SHA, err)
			}
			if made != commit.tree {
				return fmt.Errorf("%w: commit %s", errOtherChange, saved.SHA)
			}
			pairs, shown = append(pairs, [2]string{from[index], made}), append(shown, parent.Files)
		}
		trees[saved.SHA] = commit.tree
	}
	if err := c.writeCommits(ctx, change.Commits); err != nil {
		return err
	}
	from, err := c.treeOf(ctx, head, trees)
	if err != nil {
		return err
	}
	made, err := apply(from, change.UncommittedDiff)
	if err != nil {
		return fmt.Errorf("apply the uncommitted changes: %w", err)
	}
	if made != tree {
		return fmt.Errorf("%w: the uncommitted changes", errOtherChange)
	}
	return c.checkShown(ctx, append(pairs, [2]string{from, made}), append(shown, change.Uncommitted))
}

func (c cleanGit) writeCommits(ctx context.Context, commits []contract.CommitChange) error {
	if len(commits) == 0 {
		return nil
	}
	objects := filepath.Join(c.directory, "commits")
	if err := os.Mkdir(objects, 0o700); err != nil {
		return err
	}
	var paths, want []string
	for _, commit := range commits {
		path := filepath.Join(objects, commit.SHA)
		if err := os.WriteFile(path, []byte(commit.Object), 0o600); err != nil {
			return err
		}
		paths, want = append(paths, path), append(want, commit.SHA)
	}
	if err := Chown(objects, c.user); err != nil {
		return err
	}
	written, err := c.lines(ctx, strings.Join(paths, "\n")+"\n", "hash-object", "-t", "commit", "-w", "--literally", "--no-filters", "--stdin-paths")
	if err != nil {
		return err
	}
	if !slices.Equal(written, want) {
		return errOtherChange
	}
	return nil
}

func (c cleanGit) checkShown(ctx context.Context, pairs [][2]string, shown [][]contract.FileChange) error {
	raw, err := c.diffs(ctx, pairs, maxHistoryBytes, "--raw", "--no-abbrev", "--no-renames")
	if err != nil {
		return err
	}
	for index, files := range shown {
		want, got := map[string]bool{}, map[string]bool{}
		for line := range strings.Lines(raw[index]) {
			fields, name, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
			kind, path := fields[len(fields)-1:], contract.DiffPath(name)
			// Git shows a file that becomes a link as one removed and one added file.
			if kind == "T" {
				want["D "+path], want["A "+path] = true, true
				continue
			}
			want[kind+" "+path] = true
		}
		for _, file := range files {
			switch file.Kind {
			case contract.FileAdded:
				got["A "+file.Path] = true
			case contract.FileDeleted:
				got["D "+file.Path] = true
			case contract.FileRenamed:
				got["D "+file.OldPath], got["A "+file.Path] = true, true
			default:
				got["M "+file.Path] = true
			}
		}
		for name := range want {
			if !got[name] {
				return fmt.Errorf("the gate cannot show the file %q", name[2:])
			}
		}
		if len(got) != len(want) {
			return errors.New("the gate shows a file that the change does not have")
		}
	}
	return nil
}
