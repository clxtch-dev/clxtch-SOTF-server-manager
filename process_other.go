// Copyright (c) 2026 clxtch.dev
//go:build !windows

package main

import (
	"os"
	"os/exec"
)

func setProcessGroup(cmd *exec.Cmd)                {}
func containProcess(cmd *exec.Cmd) (func(), error) { return func() {}, nil }
func stopProcessGroup(cmd *exec.Cmd) error         { return cmd.Process.Signal(os.Interrupt) }
