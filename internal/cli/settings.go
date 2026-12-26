package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/LeonBerner/tsune/internal/agentrunner"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/runnerconfig"
	"github.com/LeonBerner/tsune/internal/strictyaml"
	"github.com/spf13/cobra"
)

const (
	configFile = "config.yaml"
	runnerFile = "runner.yaml"
)

var plainInShell = regexp.MustCompile(`^[\w@%+=:,./-]+$`)

func loadConfig(options *commandOptions) (config.Config, error) {
	path, err := settingsPath(options.configPath, configFile)
	if err != nil {
		return config.Config{}, err
	}
	load := config.LoadConfig
	if options.configPath == "" {
		load = config.LoadOptional
	}
	loaded, err := load(path)
	if err != nil {
		return config.Config{}, wrongUse(err)
	}
	return loaded, nil
}

func loadRunnerConfig(options *commandOptions) (agentrunner.Settings, error) {
	path, err := settingsPath(options.configPath, runnerFile)
	if err != nil {
		return agentrunner.Settings{}, err
	}
	load := runnerconfig.Load
	if options.configPath == "" {
		load = runnerconfig.LoadOptional
	}
	settings, err := load(path)
	if err != nil {
		return agentrunner.Settings{}, err
	}
	if settings.Sandbox.Enabled {
		warnAboutMissingDeny(options.stderr, settings.Sandbox.Deny)
	}
	folder := filepath.Dir(path)
	settings.Sandbox.Deny = append(settings.Sandbox.Deny, path, filepath.Join(folder, configFile), filepath.Join(folder, config.StateDir))
	settings.Sandbox.Unwritable = append(settings.Sandbox.Unwritable, filepath.Join(folder, config.FactoryDir))
	return settings, nil
}

func warnAboutMissingDeny(stderr io.Writer, paths []string) {
	for _, path := range paths {
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(stderr, "tsune: warning: sandbox.deny: %s does not exist, so check its name. The runner closes this path if it appears later\n", path)
		}
	}
}

func settingsPath(configPath, name string) (string, error) {
	if configPath != "" {
		return filepath.Abs(configPath)
	}
	folder, err := defaultFolder()
	if err != nil {
		return "", wrongUse(fmt.Errorf("%w, or name a settings file with --config", err))
	}
	return filepath.Join(folder, name), nil
}

func defaultFolder() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return "", fmt.Errorf("HOME is %q, so Tsune cannot find its folder ~/.tsune; set HOME to an absolute path", home)
	}
	folder := filepath.Join(home, ".tsune")
	if link := strictyaml.BrokenLink(folder); link != nil {
		return "", fmt.Errorf("%w; correct the link", link)
	}
	return folder, nil
}

func makeDefaultFolder() (made bool, err error) {
	folder, err := defaultFolder()
	if err != nil {
		return false, err
	}
	err = os.Mkdir(folder, 0o700)
	made = err == nil
	if errors.Is(err, fs.ErrExist) {
		// The folder of a person can be a link, such as one to their dotfiles.
		var info fs.FileInfo
		if info, err = os.Stat(folder); err == nil && !info.IsDir() {
			err = fmt.Errorf("%s is not a folder", folder)
		}
	}
	if err != nil {
		return false, fmt.Errorf("make the folder of Tsune: %w", err)
	}
	return made, nil
}

func checkConfigFlag(command *cobra.Command, path string) error {
	if path == "" {
		return errors.New("--config is empty; name a settings file, or leave out --config to use ~/.tsune")
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return nil
	}
	name := configFile
	_, names, _ := strings.Cut(command.CommandPath(), " ")
	switch first, _, _ := strings.Cut(names, " "); first {
	case "init":
		return initTakesFolder(path)
	case "runner", "kubernetes":
		name = runnerFile
	}
	return fmt.Errorf("--config takes a file, and %s is a folder; use%s", path, configFlag(filepath.Join(path, name)))
}

func configFlag(configPath string) string {
	if configPath == "" {
		return ""
	}
	return " --config " + shellWord(configPath)
}

// configFlagFor is empty for the file that a command reads without --config.
func configFlagFor(settings string) string {
	if usual, err := settingsPath("", configFile); err == nil && settings == usual {
		return ""
	}
	return configFlag(settings)
}

func shellWord(text string) string {
	if plainInShell.MatchString(text) {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}
