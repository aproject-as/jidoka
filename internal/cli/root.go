package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/LeonBerner/tsune/internal/runner"
	"github.com/LeonBerner/tsune/internal/updater"
	"github.com/spf13/cobra"
)

type commandOptions struct {
	configPath string
	stdin      io.Reader
	stdout     io.Writer
	stderr     io.Writer
	version    string
}

func Execute(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, version string) int {
	options := &commandOptions{stdin: stdin, stdout: stdout, stderr: stderr, version: version}
	root := newRootCommand(options)
	root.SetArgs(args)
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)
	flagsRead := true
	root.SetFlagErrorFunc(func(command *cobra.Command, err error) error {
		flagsRead = false
		if command.HasSubCommands() {
			if wrongName := command.ValidateArgs(command.Flags().Args()); wrongName != nil {
				return wrongName
			}
		}
		return err
	})
	started := false
	checkSettings := root.PersistentPreRunE
	root.PersistentPreRunE = func(command *cobra.Command, args []string) error {
		if err := checkSettings(command, args); err != nil {
			return err
		}
		// Cobra checks these flags only after this function, and a wrong flag is wrong use.
		if err := errors.Join(command.ValidateRequiredFlags(), command.ValidateFlagGroups()); err != nil {
			return err
		}
		started = true
		if command.Flags().Lookup(jsonFlag) != nil {
			context.AfterFunc(ctx, func() { endWritesAfter(stdout, 0) })
		}
		return nil
	}
	command, err := root.ExecuteContextC(ctx)
	if err == nil {
		return 0
	}
	if outcome, ok := errors.AsType[*runner.OutcomeError](err); ok {
		fmt.Fprintf(stderr, "tsune: %s\n", errorText(outcome))
		return outcome.ExitCode
	}
	kind := kindOf(ctx, command, started, err)
	if kind == interrupted {
		err = errors.New(interruptedText(err))
		endWritesAfter(stderr, time.Second)
	}
	printError(stderr, kind, err, wantsJSON(command, args, flagsRead))
	return kind.exitCode
}

func newGroup(name, short, long string) *cobra.Command {
	return &cobra.Command{
		Use:   name,
		Short: short,
		Long:  long,
		Args:  cobra.NoArgs,
		RunE:  func(command *cobra.Command, _ []string) error { return command.Help() },
	}
}

func newRootCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	root := &cobra.Command{
		Use:   "tsune",
		Short: "Assign work to coding agents and track every run",
		Long: "Assign work to coding agents and track every run.\n\n" +
			"With no command, on a terminal, tsune starts the terminal interface. It shows to which server it is connected, and q ends it. " +
			"In a pipe, it prints this help.",
		SilenceErrors: true,
		SilenceUsage:  true,
		PersistentPreRunE: func(command *cobra.Command, _ []string) error {
			if !command.Flags().Changed("config") {
				return nil
			}
			return checkConfigFlag(command, options.configPath)
		},
		RunE: func(command *cobra.Command, args []string) error {
			if !showsProgram(args, options.stdin, options.stdout) {
				return command.Help()
			}
			return runProgram(command.Context(), options, server)
		},
	}
	// After the first AddCommand, each command would inherit these flags.
	server.add(root, "API token that can read")
	root.PersistentFlags().StringVar(&options.configPath, "config", "", "settings file, whose directory then takes the place of ~/.tsune (default ~/.tsune/config.yaml, or ~/.tsune/runner.yaml for a runner)")
	root.AddCommand(newInitCommand(options))
	root.AddCommand(newSetupCommand(options))
	root.AddCommand(newStartCommand(options))
	root.AddCommand(newReloadCommand(options))
	root.AddCommand(newEvalCommand(options))
	root.AddCommand(newBlameCommand(options))
	root.AddCommand(newJobCommand(options))
	root.AddCommand(newProjectCommand(options))
	root.AddCommand(newRunnerCommand(options))
	root.AddCommand(newTokenCommand(options))
	root.AddCommand(newForgeCommand(options))
	root.AddCommand(newInviteCommand(options))
	root.AddCommand(newUserCommand(options))
	root.AddCommand(newAdminCommand(options))
	root.AddCommand(newUpdateCommand(options))
	root.AddCommand(newKubernetesCommand(options))
	root.AddCommand(newInsideCommand(options))
	root.AddCommand(newAgentLogCommand(options))
	root.AddCommand(newAgentCommand(options))
	root.AddCommand(newCheckoutCommand(options))
	root.AddCommand(newPRCommand(options))
	root.AddCommand(newPushCommand(options))
	root.AddCommand(newMergeCommand(options))
	root.AddCommand(newVerdictCommand(options))
	root.AddCommand(newGateCommand(options))
	root.AddCommand(newCheckCommand(options))
	root.AddCommand(newVerifyCommand(options))
	root.AddCommand(newHoldoutCommand(options))
	root.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print the Tsune version",
		Args:  cobra.NoArgs,
		Run: func(_ *cobra.Command, _ []string) {
			fmt.Fprintln(options.stdout, options.version)
		},
	})
	return root
}

func newUpdateCommand(options *commandOptions) *cobra.Command {
	var requestedVersion string
	var allowDowngrade bool
	update := &cobra.Command{
		Use:   "update",
		Short: "Update Tsune to the latest or a specific released version",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			result, err := updater.Update(command.Context(), updater.Options{
				Version:        requestedVersion,
				Current:        options.version,
				AllowDowngrade: allowDowngrade,
			})
			if err != nil {
				return err
			}
			if result.AlreadyCurrent {
				fmt.Fprintf(options.stdout, "tsune %s is already installed\n", result.Version)
				return nil
			}
			fmt.Fprintf(options.stdout, "updated tsune to %s\n", result.Version)
			return nil
		},
	}
	update.Flags().StringVar(&requestedVersion, "version", "", "release version to install, such as v0.5.0 (default latest)")
	update.Flags().BoolVar(&allowDowngrade, "allow-downgrade", false, "install a release older than the running one")
	return update
}
