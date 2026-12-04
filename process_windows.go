// Copyright (c) 2026 clxtch.dev
package main

import (
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"
)

const (
	createNewProcessGroup = 0x00000200
	ctrlBreakEvent        = 1
	extendedLimitClass    = 9
	killOnJobClose        = 0x2000
	processSetQuota       = 0x0100
	processTerminate      = 0x0001
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	generateConsoleCtrlEvent = kernel32.NewProc("GenerateConsoleCtrlEvent")
	createJobObject          = kernel32.NewProc("CreateJobObjectW")
	setJobInformation        = kernel32.NewProc("SetInformationJobObject")
	assignProcessToJob       = kernel32.NewProc("AssignProcessToJobObject")
)

type basicJobLimits struct {
	perProcessTime     int64
	perJobTime         int64
	flags              uint32
	minWorkingSet      uintptr
	maxWorkingSet      uintptr
	activeProcessLimit uint32
	affinity           uintptr
	priority           uint32
	schedulingClass    uint32
}

type extendedJobLimits struct {
	basic              basicJobLimits
	ioCounters         [6]uint64
	processMemoryLimit uintptr
	jobMemoryLimit     uintptr
	peakProcessMemory  uintptr
	peakJobMemory      uintptr
}

func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup}
}

func containProcess(cmd *exec.Cmd) (release func(), failure error) {
	job, _, callErr := createJobObject.Call(0, 0)
	if job == 0 {
		return nil, fmt.Errorf("create Windows job object: %w", callErr)
	}
	defer func() {
		if failure != nil {
			_ = syscall.CloseHandle(syscall.Handle(job))
		}
	}()
	limits := extendedJobLimits{basic: basicJobLimits{flags: killOnJobClose}}
	ok, _, callErr := setJobInformation.Call(job, extendedLimitClass, uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits))
	if ok == 0 {
		return nil, fmt.Errorf("configure Windows job object: %w", callErr)
	}
	process, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(cmd.Process.Pid))
	if err != nil {
		return nil, fmt.Errorf("open managed process: %w", err)
	}
	defer syscall.CloseHandle(process)
	ok, _, callErr = assignProcessToJob.Call(job, uintptr(process))
	if ok == 0 {
		return nil, fmt.Errorf("contain game process: %w", callErr)
	}
	return func() { _ = syscall.CloseHandle(syscall.Handle(job)) }, nil
}

func stopProcessGroup(cmd *exec.Cmd) error {
	ok, _, err := generateConsoleCtrlEvent.Call(ctrlBreakEvent, uintptr(cmd.Process.Pid))
	if ok == 0 {
		return fmt.Errorf("could not signal the server console: %w", err)
	}
	return nil
}
