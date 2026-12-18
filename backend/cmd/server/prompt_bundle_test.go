package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadRealizerPromptBundlePrefersV11(t *testing.T) {
	bundle := loadRealizerPromptBundle()
	if bundle == nil {
		t.Fatal("bundle is nil")
	}
	version, hash, source := bundle.Provenance()
	if version != "v1.1" || hash == "" || source != "bundle" {
		t.Fatalf("provenance = %q/%q/%q, want v1.1 bundle", version, hash, source)
	}
	prompt := bundle.File("realizer_system")
	for _, want := range []string{"稳定人格与立场", "反谄媚", "first_meeting", "禁止恋爱化"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("v1.1 prompt missing %q", want)
		}
	}
}

func TestLoadRealizerPromptBundleFallsBackToBuiltinWhenBundlesMissing(t *testing.T) {
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	temp := t.TempDir()
	if err := os.Chdir(temp); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })
	bundle := loadRealizerPromptBundle()
	if bundle == nil {
		t.Fatal("fallback bundle is nil")
	}
	version, hash, source := bundle.Provenance()
	if version != "builtin" || hash == "" || source != "fallback" {
		t.Fatalf("fallback provenance = %q/%q/%q", version, hash, source)
	}
	if !strings.Contains(bundle.File("realizer_system"), "球球") {
		t.Fatalf("unexpected fallback prompt: %q", bundle.File("realizer_system"))
	}
}

func TestLoadRealizerPromptBundleFallsBackToV10(t *testing.T) {
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(original, "..", "..", "prompts", "v1.0")
	temp := t.TempDir()
	target := filepath.Join(temp, "prompts", "v1.0")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"manifest.json", "realizer_system.txt"} {
		body, err := os.ReadFile(filepath.Join(source, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(target, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chdir(temp); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })
	bundle := loadRealizerPromptBundle()
	if bundle == nil {
		t.Fatal("bundle is nil")
	}
	version, hash, sourceName := bundle.Provenance()
	if version != "v1.0" || hash == "" || sourceName != "bundle" {
		t.Fatalf("v1.0 fallback provenance = %q/%q/%q", version, hash, sourceName)
	}
	if !strings.Contains(bundle.File("realizer_system"), "语言实现层") {
		t.Fatalf("unexpected v1.0 prompt: %q", bundle.File("realizer_system"))
	}
}
