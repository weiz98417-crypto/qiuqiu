package promptbundle

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const ManifestFileName = "manifest.json"

type ManifestFile struct {
	Name   string `json:"name"`
	Role   string `json:"role"`
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
	Tokens int    `json:"tokens,omitempty"`
}

type Manifest struct {
	BundleID string         `json:"bundleId"`
	Version  string         `json:"version"`
	Status   string         `json:"status"`
	Locale   string         `json:"locale,omitempty"`
	Files    []ManifestFile `json:"files"`
}

type Bundle struct {
	Manifest       Manifest
	Files          map[string]string
	Hash           string
	Source         string // bundle or fallback
	FallbackReason string
}

func (bundle *Bundle) File(name string) string {
	if bundle == nil {
		return ""
	}
	return bundle.Files[name]
}

func (bundle *Bundle) Provenance() (version, hash, source string) {
	if bundle == nil {
		return "", "", ""
	}
	return bundle.Manifest.Version, bundle.Hash, bundle.Source
}

// Load validates dir/manifest.json and all referenced files. When the bundle is
// missing, corrupt, or not published, it falls back to the embedded fallback
// files and reports Source="fallback" with a reason.
func Load(dir string, fallback map[string]string) (*Bundle, error) {
	bundle, err := loadValidated(dir)
	if err == nil {
		bundle.Source = "bundle"
		return bundle, nil
	}
	if len(fallback) == 0 {
		return nil, err
	}
	return fallbackBundle(fallback, err), nil
}

func loadValidated(dir string) (*Bundle, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, fmt.Errorf("prompt bundle directory is required")
	}
	manifestPath := filepath.Join(dir, ManifestFileName)
	body, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	var manifest Manifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return nil, fmt.Errorf("decode manifest: %w", err)
	}
	if err := validateManifest(manifest); err != nil {
		return nil, err
	}
	cleanDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve bundle dir: %w", err)
	}
	files := make(map[string]string, len(manifest.Files))
	for _, entry := range manifest.Files {
		relative := strings.TrimSpace(entry.File)
		if filepath.IsAbs(relative) || strings.Contains(relative, "..") {
			return nil, fmt.Errorf("prompt file %q escapes bundle directory", entry.File)
		}
		target := filepath.Join(cleanDir, relative)
		absTarget, err := filepath.Abs(target)
		if err != nil || !strings.HasPrefix(absTarget, cleanDir+string(filepath.Separator)) && absTarget != cleanDir {
			return nil, fmt.Errorf("prompt file %q escapes bundle directory", entry.File)
		}
		content, err := os.ReadFile(absTarget)
		if err != nil {
			return nil, fmt.Errorf("read prompt file %q: %w", entry.File, err)
		}
		sum := sha256.Sum256(content)
		actual := hex.EncodeToString(sum[:])
		if !strings.EqualFold(actual, strings.TrimSpace(entry.SHA256)) {
			return nil, fmt.Errorf("prompt file %q hash mismatch", entry.File)
		}
		files[entry.Name] = string(content)
	}
	return &Bundle{Manifest: manifest, Files: files, Hash: manifestHash(manifest)}, nil
}

func validateManifest(manifest Manifest) error {
	if strings.TrimSpace(manifest.BundleID) == "" {
		return fmt.Errorf("manifest bundleId is required")
	}
	if strings.TrimSpace(manifest.Version) == "" {
		return fmt.Errorf("manifest version is required")
	}
	if !strings.EqualFold(strings.TrimSpace(manifest.Status), "published") {
		return fmt.Errorf("manifest status %q is not published", manifest.Status)
	}
	if len(manifest.Files) == 0 {
		return fmt.Errorf("manifest files are required")
	}
	seen := map[string]bool{}
	for _, entry := range manifest.Files {
		if strings.TrimSpace(entry.Name) == "" || strings.TrimSpace(entry.Role) == "" || strings.TrimSpace(entry.File) == "" || strings.TrimSpace(entry.SHA256) == "" {
			return fmt.Errorf("manifest file entries require name, role, file, and sha256")
		}
		if seen[entry.Name] {
			return fmt.Errorf("duplicate prompt file name %q", entry.Name)
		}
		seen[entry.Name] = true
	}
	return nil
}

func manifestHash(manifest Manifest) string {
	canonical := struct {
		BundleID string         `json:"bundleId"`
		Version  string         `json:"version"`
		Status   string         `json:"status"`
		Locale   string         `json:"locale,omitempty"`
		Files    []ManifestFile `json:"files"`
	}{manifest.BundleID, manifest.Version, manifest.Status, manifest.Locale, append([]ManifestFile(nil), manifest.Files...)}
	sort.Slice(canonical.Files, func(i, j int) bool { return canonical.Files[i].Name < canonical.Files[j].Name })
	body, _ := json.Marshal(canonical)
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func fallbackBundle(files map[string]string, cause error) *Bundle {
	namespace := make(map[string]string, len(files))
	fileEntries := make([]ManifestFile, 0, len(files))
	for name, content := range files {
		namespace[name] = content
		sum := sha256.Sum256([]byte(content))
		fileEntries = append(fileEntries, ManifestFile{
			Name: name, Role: "system", File: name,
			SHA256: hex.EncodeToString(sum[:]), Tokens: len([]rune(content)),
		})
	}
	sort.Slice(fileEntries, func(i, j int) bool { return fileEntries[i].Name < fileEntries[j].Name })
	manifest := Manifest{BundleID: "builtin", Version: "builtin", Status: "published", Files: fileEntries}
	return &Bundle{
		Manifest:       manifest,
		Files:          namespace,
		Hash:           manifestHash(manifest),
		Source:         "fallback",
		FallbackReason: cause.Error(),
	}
}
