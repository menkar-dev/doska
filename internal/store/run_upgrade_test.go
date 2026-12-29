//go:build !pg && !ui

package store

var launchTables = []string{"launch_projects", "runners", "runner_projects", "launch_people", "launch_home", "agent_runs"}
