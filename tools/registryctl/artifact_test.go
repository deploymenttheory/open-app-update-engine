package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/deploymenttheory/open-app-update-engine/internal/app/config"
)

func TestArtifactCommands(t *testing.T) {
	cleanConfigEnv(t)
	for _, name := range []string{"collect", "inspect"} {
		var out bytes.Buffer
		if err := run(
			[]string{name, "--help"},
			&out,
			&bytes.Buffer{},
		); err != nil ||
			!strings.Contains(out.String(), "--input") {
			t.Fatalf("missing %s --input: %v", name, err)
		}
	}
}

const abc = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"

type artifactRT func(*http.Request) (*http.Response, error)

func (fn artifactRT) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func jobFixture(t *testing.T) (replayJob, map[string]any) {
	j := newReplay(t)
	t.Setenv("RUNNER_TEMP", t.TempDir())
	writeFixture(t, j.root, "profile.json", j.profile)
	profile, _ := os.ReadFile(filepath.Join(j.root, "profile.json"))
	ref := fmt.Sprintf("sha256:%x", sha256.Sum256(profile))
	c := map[string]any{
		"target":   target,
		"arch":     "x64",
		"version":  "1.7",
		"url":      "https://files.example.org/app-1.7.msi",
		"url_kind": "versioned",
		"source":   endpoint,
		"profile":  ref,
		"ref":      "sha256:" + abc,
		"seen_at":  observed,
	}
	return j, map[string]any{
		"schema":  "artifact/v1",
		"run":     "demo",
		"commit":  strings.Repeat("a", 40),
		"profile": ref,
		"claims":  []map[string]any{c},
	}
}

func stage(
	t *testing.T,
	j replayJob,
	job map[string]any,
	rt artifactRT,
	op string,
) (string, error) {
	t.Helper()
	writeFixture(t, j.root, "products/vendor/app.json", j.product)
	writeFixture(t, j.root, "job.json", job)
	input := "job.json"
	if op == "inspect" {
		input = "out/inspect.json"
	}
	cmd := artifactCommand(op, rt)
	cmd.SilenceUsage = true
	config.AddFlags(cmd.PersistentFlags())
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(io.Discard)
	cmd.SetArgs(
		[]string{
			"--products",
			filepath.Join(j.root, "products"),
			"--input",
			filepath.Join(j.root, input),
			"--profile",
			filepath.Join(j.root, "profile.json"),
			"--output",
			filepath.Join(j.root, "out"),
			"--platform",
			strings.Split(job["claims"].([]map[string]any)[0]["target"].(string), "/")[3],
			"--max-bytes",
			"3",
		},
	)
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

func TestCollectBytes(t *testing.T) {
	for _, mode := range []string{"ok", "redirect", "unapproved", "interrupt", "large", "sha512", "replacement"} {
		t.Run(mode, func(t *testing.T) {
			j, job := jobFixture(t)
			if mode == "sha512" {
				job["claims"].([]map[string]any)[0]["digest"] = map[string]string{
					"algorithm": "sha512",
					"encoding":  "hex",
					"value":     strings.Repeat("0", 128),
				}
			}
			if mode == "replacement" {
				job["pins"] = map[string]string{"1.7": strings.Repeat("e", 64)}
			}
			calls := 0
			rt := artifactRT(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Host != "files.example.org" || r.URL.Scheme != "https" {
					t.Fatal("unapproved request")
				}
				body := "abc"
				size := int64(3)
				if mode == "large" {
					body = "abcd"
					size = -1
				}
				if mode == "interrupt" {
					size = 4
				}
				res := &http.Response{
					StatusCode:    200,
					Header:        http.Header{},
					ContentLength: size,
					Body:          io.NopCloser(strings.NewReader(body)),
					Request:       r,
				}
				if calls == 1 && (mode == "redirect" || mode == "unapproved") {
					host := "files.example.org"
					if mode == "unapproved" {
						host = "unapproved.example.org"
					}
					res.Header.Set("Location", "https://"+host+"/file?sig=secret-value")
					res.StatusCode = 302
				}
				return res, nil
			})
			out, err := stage(t, j, job, rt, "collect")
			if strings.Contains(fmt.Sprint(out, err), "secret-value") ||
				strings.Contains(out, os.Getenv("RUNNER_TEMP")) {
				t.Fatal("private data in observation")
			}
			files, _ := os.ReadDir(os.Getenv("RUNNER_TEMP"))
			switch mode {
			case "ok", "redirect":
				if err != nil || !strings.Contains(out, abc) ||
					!strings.Contains(out, "product_manifest_sha256") ||
					!strings.Contains(out, "versioned_reference") ||
					len(files) != 1 ||
					mode == "redirect" && calls != 2 {
					t.Fatalf("missing pin or stage: %s %v", out, err)
				}
				if _, err := stage(t, j, job, rt, "inspect"); err == nil {
					t.Fatal("unregistered inspector succeeded")
				}
				files, _ = os.ReadDir(os.Getenv("RUNNER_TEMP"))
				if len(files) != 0 {
					t.Fatal("failed inspection left bytes")
				}
			case "sha512", "replacement":
				if err != nil || !strings.Contains(out, "hold") || len(files) != 0 ||
					mode == "replacement" && !strings.Contains(out, "digest_mismatch") {
					t.Fatalf("expected review: %s %v", out, err)
				}
			default:
				if err == nil || len(files) > 0 || strings.Contains(out, abc) {
					t.Fatalf("failed transfer admitted: %s %v", out, err)
				}
			}
		})
	}
}

func TestCollectionHandoff(t *testing.T) {
	j, job := jobFixture(t)
	rt := artifactRT(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode:    200,
			Body:          io.NopCloser(strings.NewReader("abc")),
			ContentLength: 3,
		}, nil
	})
	if _, err := stage(t, j, job, rt, "collect"); err != nil {
		t.Fatal(err)
	}
	legacy, err := os.ReadFile(filepath.Join(j.root, "out", "inspect.json"))
	if err != nil {
		t.Fatal(err)
	}
	handoff, err := os.ReadFile(filepath.Join(j.root, "out", "collection.json"))
	if err != nil || !bytes.Equal(handoff, legacy) {
		t.Fatalf("missing collection handoff %v", err)
	}
}
