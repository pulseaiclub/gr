package gr

import (
	"context"
	"errors"
	"os/exec"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/interp"
)

func execBuiltin(ctx context.Context, args []string) error {
	hc := interp.HandlerCtx(ctx)
	if args[0] == "__gr_printf" {
		args[0] = "printf"
	}
	if run, ok := builtins[args[0]]; ok {
		return run(ctx, hc, args)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = hc.Dir
	cmd.Env = environment(hc.Env)
	cmd.Stdin = hc.Stdin
	cmd.Stdout = hc.Stdout
	cmd.Stderr = hc.Stderr
	err := cmd.Run()
	if err == nil {
		return nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return interp.ExitStatus(exitErr.ExitCode())
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

type builtinFunc func(context.Context, interp.HandlerContext, []string) error

var builtins = map[string]builtinFunc{}

func environment(env expand.Environ) []string {
	var pairs []string
	env.Each(func(name string, vr expand.Variable) bool {
		if vr.Exported && vr.Kind == expand.String {
			pairs = append(pairs, name+"="+vr.Str)
		}
		return true
	})
	return pairs
}

func lines(text string) []string {
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}
