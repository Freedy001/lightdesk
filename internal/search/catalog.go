package search

import (
	"encoding/json"
	"os"
	"runtime"
	"strings"
)

const (
	// RuntimeReleaseTag pins the official cross-platform llama.cpp release used for local inference.
	RuntimeReleaseTag = "b12774"

	defaultRuntimeBase = "https://github.com/ggml-org/llama.cpp/releases/download/" + RuntimeReleaseTag
)

// RuntimeArchive describes a platform-specific prebuilt llama-server archive.
type RuntimeArchive struct {
	Tag         string `json:"tag"`
	Target      string `json:"target"` // e.g. darwin-arm64-metal, windows-amd64-vulkan
	ArchiveName string `json:"archive_name"`
	URL         string `json:"url"`
	SHA256      string `json:"sha256,omitempty"`
	SizeBytes   int64  `json:"size_bytes"`
}

// CatalogOverride supplies a custom llama-server runtime catalog.
type CatalogOverride struct {
	RuntimeBaseURL  string           `json:"runtime_base_url,omitempty"`
	RuntimeArchives []RuntimeArchive `json:"runtime_archives,omitempty"`
}

var builtinRuntimeArchives = []RuntimeArchive{
	{
		Tag:         RuntimeReleaseTag,
		Target:      "darwin-arm64-metal",
		ArchiveName: "llama-" + RuntimeReleaseTag + "-bin-macos-arm64.tar.gz",
		URL:         defaultRuntimeBase + "/llama-" + RuntimeReleaseTag + "-bin-macos-arm64.tar.gz",
		SizeBytes:   34 << 20,
	},
	{
		Tag:         RuntimeReleaseTag,
		Target:      "darwin-amd64-cpu",
		ArchiveName: "llama-" + RuntimeReleaseTag + "-bin-macos-x64.tar.gz",
		URL:         defaultRuntimeBase + "/llama-" + RuntimeReleaseTag + "-bin-macos-x64.tar.gz",
		SizeBytes:   32 << 20,
	},
	{
		Tag:         RuntimeReleaseTag,
		Target:      "windows-amd64-vulkan",
		ArchiveName: "llama-" + RuntimeReleaseTag + "-bin-win-vulkan-x64.zip",
		URL:         defaultRuntimeBase + "/llama-" + RuntimeReleaseTag + "-bin-win-vulkan-x64.zip",
		SizeBytes:   42 << 20,
	},
	{
		Tag:         RuntimeReleaseTag,
		Target:      "windows-amd64-cpu",
		ArchiveName: "llama-" + RuntimeReleaseTag + "-bin-win-cpu-x64.zip",
		URL:         defaultRuntimeBase + "/llama-" + RuntimeReleaseTag + "-bin-win-cpu-x64.zip",
		SizeBytes:   28 << 20,
	},
	{
		Tag:         RuntimeReleaseTag,
		Target:      "linux-amd64-vulkan",
		ArchiveName: "llama-" + RuntimeReleaseTag + "-bin-ubuntu-vulkan-x64.tar.gz",
		URL:         defaultRuntimeBase + "/llama-" + RuntimeReleaseTag + "-bin-ubuntu-vulkan-x64.tar.gz",
		SizeBytes:   40 << 20,
	},
	{
		Tag:         RuntimeReleaseTag,
		Target:      "linux-amd64-cpu",
		ArchiveName: "llama-" + RuntimeReleaseTag + "-bin-ubuntu-x64.tar.gz",
		URL:         defaultRuntimeBase + "/llama-" + RuntimeReleaseTag + "-bin-ubuntu-x64.tar.gz",
		SizeBytes:   26 << 20,
	},
	{
		Tag:         RuntimeReleaseTag,
		Target:      "linux-arm64-cpu",
		ArchiveName: "llama-" + RuntimeReleaseTag + "-bin-ubuntu-arm64.tar.gz",
		URL:         defaultRuntimeBase + "/llama-" + RuntimeReleaseTag + "-bin-ubuntu-arm64.tar.gz",
		SizeBytes:   26 << 20,
	},
}

func loadCatalogOverride() *CatalogOverride {
	path := strings.TrimSpace(os.Getenv("LIGHTDESK_MODEL_CATALOG"))
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var ov CatalogOverride
	if json.Unmarshal(data, &ov) != nil {
		return nil
	}
	return &ov
}

// RuntimeTarget resolves the canonical runtime archive target for the current host and accel preference.
func RuntimeTarget(accel AccelMode) string {
	backend := "cpu"
	if accel != AccelCPU {
		switch runtime.GOOS {
		case "darwin":
			if runtime.GOARCH == "arm64" {
				backend = "metal"
			}
		case "windows":
			if runtime.GOARCH == "amd64" {
				backend = "vulkan"
			}
		case "linux":
			if runtime.GOARCH == "amd64" {
				if _, err := os.Stat("/dev/nvidia0"); err == nil {
					backend = "vulkan"
				} else if _, err := os.Stat("/dev/dri/renderD128"); err == nil {
					backend = "vulkan"
				}
			}
		}
	}
	return runtimeTargetKey(backend)
}

func runtimeTargetKey(backend string) string {
	return runtime.GOOS + "-" + runtime.GOARCH + "-" + backend
}

// FindRuntimeArchive looks up the prebuilt llama-server archive for target, falling back to CPU.
func FindRuntimeArchive(target string) *RuntimeArchive {
	archives := builtinRuntimeArchives
	if ov := loadCatalogOverride(); ov != nil && len(ov.RuntimeArchives) > 0 {
		archives = ov.RuntimeArchives
	}
	for _, a := range archives {
		if a.Target == target {
			copyA := a
			return &copyA
		}
	}
	cpuTarget := runtime.GOOS + "-" + runtime.GOARCH + "-cpu"
	for _, a := range archives {
		if a.Target == cpuTarget {
			copyA := a
			return &copyA
		}
	}
	return nil
}

// ResolveRuntimeURLs returns candidate URLs for downloading a platform runtime archive.
func ResolveRuntimeURLs(archive RuntimeArchive, mirror MirrorMode, customMirror string) []string {
	if envBase := strings.TrimRight(strings.TrimSpace(os.Getenv("LIGHTDESK_RUNTIME_BASE_URL")), "/"); envBase != "" {
		return []string{envBase + "/" + archive.ArchiveName}
	}
	if ov := loadCatalogOverride(); ov != nil && ov.RuntimeBaseURL != "" {
		base := strings.TrimRight(ov.RuntimeBaseURL, "/")
		return []string{base + "/" + archive.ArchiveName}
	}
	custom := strings.TrimRight(strings.TrimSpace(customMirror), "/")
	if mirror == MirrorCustom && custom != "" {
		return []string{custom + "/" + archive.ArchiveName, archive.URL}
	}
	return []string{archive.URL}
}

// ServerBinaryName returns the platform-appropriate llama-server executable filename.
func ServerBinaryName() string {
	if runtime.GOOS == "windows" {
		return "llama-server.exe"
	}
	return "llama-server"
}
