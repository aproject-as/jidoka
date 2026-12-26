// Package tui has the screens of the terminal interface.
package tui

import tea "charm.land/bubbletea/v2"

type state struct{ address, reason string }

type connected struct{ address string }

type notConnected struct{ reason string }

func update(before state, _ tea.Msg) (state, tea.Cmd) { return before, nil }

func view(_ state, _, _ int) string { return "" }
