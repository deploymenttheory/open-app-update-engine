//go:build unix

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

func TestWorkerInterrupt(t *testing.T) {
	if os.Getenv("REGISTRYCTL_TEST_INTERRUPT") == "1" {
		root := &cobra.Command{
			Use: "wait",
			Run: func(cmd *cobra.Command, _ []string) {
				fmt.Println("ready")
				<-cmd.Context().Done()
				if !errors.Is(cmd.Context().Err(), context.Canceled) {
					t.Fatalf("cancel: %v", cmd.Context().Err())
				}
			},
		}
		root.SetArgs([]string{})
		if err := execute(root); err != nil {
			t.Fatal(err)
		}
		return
	}
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkerInterrupt$")
	cmd.Env = append(os.Environ(), "REGISTRYCTL_TEST_INTERRUPT=1")
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(pipe).ReadString('\n')
	if err != nil || line != "ready\n" {
		t.Fatalf("worker startup %q: %v", line, err)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("expected graceful cancellation: %v", err)
	}
}
