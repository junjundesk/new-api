package main

import (
	"errors"
	"os"
	"runtime"
	"syscall"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/backup"
)

const restoreTrialEnv = "NEW_API_INTERNAL_RESTORE_TRIAL"

func beginRestoreStartup() (*backup.SQLiteRestore, error) {
	id := os.Getenv(restoreTrialEnv)
	_ = os.Unsetenv(restoreTrialEnv)
	live := model.SQLiteStartupFile()
	if live == "" || runtime.GOOS != "linux" {
		return nil, nil
	}
	return backup.BeginSQLiteStartup(live, id)
}

// Replace the current process, preserving PID 1 and the original invocation.
// No shell, Docker socket, external supervisor, or client-supplied executable.
func restartApplication(trialID string) error {
	env := os.Environ()
	if trialID != "" {
		env = append(env, restoreTrialEnv+"="+trialID)
	}
	return syscall.Exec("/proc/self/exe", os.Args, env)
}

func restartWithRestore(swap backup.SQLiteRestore, shutdownErr error) error {
	trialID := ""
	if shutdownErr == nil {
		shutdownErr = swap.Install()
	}
	_ = os.RemoveAll(swap.Dir)
	if shutdownErr != nil {
		common.SysError("SQLite restore aborted: " + shutdownErr.Error())
	} else {
		trialID = swap.TaskID
	}
	// If exec itself fails there are no open DB handles. Put the original
	// back immediately, even on a host without a restart policy.
	execErr := restartApplication(trialID)
	_, rollbackErr := backup.BeginSQLiteStartup(swap.Live, "")
	return errors.Join(shutdownErr, execErr, rollbackErr)
}
