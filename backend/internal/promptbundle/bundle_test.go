package promptbundle

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func writeBundle(t *testing.T, status string, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "realizer_system.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(content))
	manifest := Manifest{
		BundleID: "qiuqiu-prompts",
		Version:  "v1.0",
		Status:   status,
		Locale:   "zh-CN",
		Files: []ManifestFile{{
			Name: "realizer_system", Role: "system", File: "realizer_system.txt",
			SHA256: hex.EncodeToString(sum[:]),
		}},
	}
	body, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(dir, ManifestFileName), body, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLoadValidatedPublishedBundle(t *testing.T) {
	dir := writeBundle(t, "published", "你是球球。")
	bundle, err := Load(dir, map[string]string{"realizer_system": "fallback"})
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Source != "bundle" || bundle.File("realizer_system") != "你是球球。" {
		t.Fatalf("unexpected bundle: %+v", bundle)
	}
	version, hash, source := bundle.Provenance()
	if version != "v1.0" || hash == "" || source != "bundle" {
		t.Fatalf("unexpected provenance: %q %q %q", version, hash, source)
	}
}

func TestCorruptOrMissingBundleFallsBackWithProvenance(t *testing.T) {
	dir := writeBundle(t, "published", "你是球球。")
	if err := os.WriteFile(filepath.Join(dir, "realizer_system.txt"), []byte("tampered"), 0o644); err != nil {
		t.Fatal(err)
	}
	bundle, err := Load(dir, map[string]string{"realizer_system": "内置兜底"})
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Source != "fallback" || bundle.File("realizer_system") != "内置兜底" {
		t.Fatalf("expected fallback bundle, got %+v", bundle)
	}
	if bundle.FallbackReason == "" {
		t.Fatal("fallback should record a reason")
	}

	missing, err := Load(filepath.Join(t.TempDir(), "missing"), map[string]string{"realizer_system": "内置兜底"})
	if err != nil {
		t.Fatal(err)
	}
	if missing.Source != "fallback" || missing.File("realizer_system") != "内置兜底" {
		t.Fatalf("missing bundle should fall back: %+v", missing)
	}
}

func TestDraftStatusFallsBack(t *testing.T) {
	dir := writeBundle(t, "draft", "草稿内容")
	bundle, err := Load(dir, map[string]string{"realizer_system": "内置兜底"})
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Source != "fallback" {
		t.Fatalf("draft bundle must not be used: %+v", bundle)
	}
}

func TestPathTraversalRejected(t *testing.T) {
	dir := t.TempDir()
	manifest := Manifest{
		BundleID: "qiuqiu-prompts", Version: "v1.0", Status: "published",
		Files: []ManifestFile{{Name: "realizer_system", Role: "system", File: "../escape.txt", SHA256: "abc"}},
	}
	body, _ := json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(dir, ManifestFileName), body, 0o644); err != nil {
		t.Fatal(err)
	}
	bundle, err := Load(dir, map[string]string{"realizer_system": "内置兜底"})
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Source != "fallback" || bundle.FallbackReason == "" {
		t.Fatalf("traversal must be rejected and fall back: %+v", bundle)
	}
}
