package git

import (
	"context"
	"strings"
)

// fakeRunner 是测试用的命令执行器。
type fakeRunner struct {
	look  map[string]string
	run   func(ctx context.Context, name string, args []string, stdin string) (Result, error)
	calls []string
}

func (f *fakeRunner) Look(name string) (string, error) {
	if path, ok := f.look[name]; ok {
		return path, nil
	}
	return "", &notFoundError{name: name}
}

func (f *fakeRunner) Run(ctx context.Context, name string, args ...string) (Result, error) {
	return f.RunInput(ctx, name, args, "")
}

func (f *fakeRunner) RunInput(ctx context.Context, name string, args []string, stdin string) (Result, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	if f.run == nil {
		return Result{}, nil
	}
	return f.run(ctx, name, args, stdin)
}

type notFoundError struct{ name string }

func (e *notFoundError) Error() string { return e.name + " not found" }

func argsOf(call string) []string { return strings.Fields(call) }
