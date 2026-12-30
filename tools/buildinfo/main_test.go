package main

import (
	"strings"
	"testing"
)

func TestBuildArgsInjectLdflags(t *testing.T) {
	args := strings.Join(buildArgs("out.exe", "./kernel/cmd/octd", "2.0.0", "abc1234"), " ")
	for _, want := range []string{
		"-trimpath",
		"-s -w",
		"config.version=2.0.0",
		"config.commit=abc1234",
		"-o out.exe",
		"./kernel/cmd/octd",
	} {
		if !strings.Contains(args, want) {
			t.Fatalf("build args 缺 %q: %s", want, args)
		}
	}
}

func TestResolveVersionCommitFormat(t *testing.T) {
	if resolveVersion() == "" {
		t.Fatal("version 不应为空")
	}
	if c := resolveCommit(); c == "" {
		t.Fatal("commit 不应为空")
	}
}
