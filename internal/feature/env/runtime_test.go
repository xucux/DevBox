package env

import "testing"

func TestRuntimeVersionLines(t *testing.T) {
	output := "\ngo version go1.24.0 windows/amd64\n\nGOROOT=D:\\Go\nGOPATH=D:\\work\n"
	if got := firstRuntimeLine(output); got != "go version go1.24.0 windows/amd64" {
		t.Fatalf("firstRuntimeLine = %q", got)
	}
	details := runtimeDetails(output, "go version go1.24.0 windows/amd64")
	want := "GOROOT=D:\\Go\nGOPATH=D:\\work"
	if details != want {
		t.Fatalf("runtimeDetails = %q, want %q", details, want)
	}
}

func TestRuntimeDetailsKeepsExtraLines(t *testing.T) {
	output := "Apache Maven 3.8.8\nMaven home: D:\\apache-maven\nJava version: 17.0.19"
	details := runtimeDetails(output, "Apache Maven 3.8.8")
	if details != "Maven home: D:\\apache-maven\nJava version: 17.0.19" {
		t.Fatalf("runtimeDetails = %q", details)
	}
}
