package git

import (
	"context"
	"strings"
	"testing"
)

func TestApplyGitChangesWritesAndVerifies(t *testing.T) {
	values := map[string]string{"user.name": "New"}
	runner := &fakeRunner{
		look: map[string]string{"git": "git"},
		run: func(ctx context.Context, name string, args []string, stdin string) (Result, error) {
			for _, arg := range args {
				if arg == "--get" {
					key := args[len(args)-1]
					return Result{Stdout: values[key] + "\n"}, nil
				}
			}
			return Result{}, nil
		},
	}

	err := applyGitChanges(context.Background(), runner, "git", []keyChange{
		{Key: "user.name", Old: "Old", New: "New"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) < 2 {
		t.Fatalf("calls = %#v", runner.calls)
	}
	if !strings.Contains(runner.calls[0], "--replace-all user.name New") {
		t.Fatalf("write call = %q", runner.calls[0])
	}
	if !strings.Contains(runner.calls[len(runner.calls)-1], "--get user.name") {
		t.Fatalf("verify call = %q", runner.calls[len(runner.calls)-1])
	}
}

func TestApplyGitChangesUnset(t *testing.T) {
	runner := &fakeRunner{
		look: map[string]string{"git": "git"},
		run: func(ctx context.Context, name string, args []string, stdin string) (Result, error) {
			for _, arg := range args {
				if arg == "--get" {
					return Result{Code: 1}, nil
				}
			}
			return Result{}, nil
		},
	}
	err := applyGitChanges(context.Background(), runner, "git", []keyChange{
		{Key: "http.proxy", Old: "http://old", New: ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(runner.calls[0], "--unset-all http.proxy") {
		t.Fatalf("unset call = %q", runner.calls[0])
	}
}

func TestApplyGitChangesVerifyMismatch(t *testing.T) {
	runner := &fakeRunner{
		look: map[string]string{"git": "git"},
		run: func(ctx context.Context, name string, args []string, stdin string) (Result, error) {
			for _, arg := range args {
				if arg == "--get" {
					return Result{Stdout: "Other\n"}, nil
				}
			}
			return Result{}, nil
		},
	}
	err := applyGitChanges(context.Background(), runner, "git", []keyChange{
		{Key: "user.name", Old: "Old", New: "New"},
	})
	if err == nil {
		t.Fatal("expected a verification error")
	}
}
