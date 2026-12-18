//go:build !windows

package main

import (
	"context"
	"fmt"
	"os/exec"
)

type e2eDesktop struct{}

func newE2EDesktop() (*e2eDesktop, error) { return nil, nil }
func (*e2eDesktop) Close() error         { return nil }

type e2eProcess struct {
	path string
	env  []string
	cmd  *exec.Cmd
}

func startE2EProcess(_ *e2eDesktop, binPath string, env []string, args ...string) (*e2eProcess, error) {
	cmd := exec.Command(binPath, args...)
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &e2eProcess{path: binPath, env: env, cmd: cmd}, nil
}

func (p *e2eProcess) Kill() error {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return nil
	}
	return p.cmd.Process.Kill()
}

func (p *e2eProcess) Wait() error {
	if p == nil || p.cmd == nil {
		return nil
	}
	return p.cmd.Wait()
}

func runE2EProcess(ctx context.Context, _ *e2eDesktop, binPath string, env []string, args ...string) error {
	cmd := exec.CommandContext(ctx, binPath, args...)
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}
