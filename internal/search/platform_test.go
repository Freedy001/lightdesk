package search

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestConfigSchema2UsesManagedModelDirectory(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "search-config.json")
	old := []byte(`{"schema":2,"mode":"local","tier_id":"balanced","rerank_enabled":true,
		"rerank_id":"rerank-2b-q4","mirror":"auto","models_dir":"/outside/models","imported_dir":"/outside/pack",
		"remote":{"base_url":"http://localhost:8090/v1","embed_model":"existing","dimensions":512}}`)
	if err := os.WriteFile(configPath, old, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Schema != 3 || cfg.Mode != ModeUnconfigured || cfg.Mirror != MirrorModelScope ||
		cfg.Embed.Filename != "" || cfg.RerankEnabled || cfg.Remote.EmbedModel != "existing" || cfg.Remote.Dimensions != 512 {
		t.Fatalf("unexpected migrated config: %+v", cfg)
	}
	data, err := MarshalConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, legacy := range []string{"models_dir", "imported_dir", "tier_id", "rerank_id"} {
		if bytes.Contains(data, []byte(legacy)) {
			t.Errorf("saved config still contains legacy setting %q", legacy)
		}
	}
}

func writeModelFixture(t *testing.T, dir, name, content string) string {
	t.Helper()
	file := filepath.Join(dir, name)
	if err := os.WriteFile(file, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestImportLocalModel(t *testing.T) {
	for _, tc := range []struct {
		name, weights string
		projector     string
		selectBoth    bool
	}{
		{name: "standalone GGUF", weights: "weights.gguf"},
		{name: "standalone BIN", weights: "weights.bin"},
		{name: "discover sibling", weights: "weights.gguf", projector: "MMPROJ-Weights.GGUF"},
		{name: "discover infix sibling", weights: "Qwen3-VL-Reranker-2B.IQ4_XS.gguf", projector: "Qwen3-VL-Reranker-2B.mmproj-f16.gguf"},
		{name: "explicit pair", weights: "weights.gguf", projector: "mmproj-weights.gguf", selectBoth: true},
		{name: "explicit infix pair", weights: "Qwen3-VL-Reranker-2B.IQ4_XS.gguf", projector: "Qwen3-VL-Reranker-2B.mmproj-f16.gguf", selectBoth: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			models, source := t.TempDir(), t.TempDir()
			weights := writeModelFixture(t, source, tc.weights, "weights")
			paths := []string{weights}
			if tc.projector != "" {
				projector := writeModelFixture(t, source, tc.projector, "projector")
				if tc.selectBoth {
					paths = []string{projector, weights}
				}
			}
			spec, err := ImportLocalModel(t.Context(), models, SlotEmbed, paths)
			if err != nil || spec.Filename != tc.weights || spec.Projector != tc.projector || spec.Source != "local" {
				t.Fatalf("import = %+v, %v", spec, err)
			}
			status := InspectLocalModel(models, spec)
			if !status.Ready || status.SizeBytes != spec.SizeBytes || status.MissingProjector() != (tc.projector == "") {
				t.Fatalf("installed status = %+v; spec = %+v", status, spec)
			}
			receipts := readVerifiedReceipts(models)
			for name, content := range map[string]string{spec.Filename: "weights", spec.Projector: "projector"} {
				if name == "" {
					continue
				}
				data, err := os.ReadFile(filepath.Join(models, name))
				wantSHA := sha256.Sum256([]byte(content))
				if err != nil || string(data) != content || receipts[name].SHA256 != hex.EncodeToString(wantSHA[:]) {
					t.Fatalf("managed file %s = %q, %v, receipt %+v", name, data, err, receipts[name])
				}
			}
		})
	}
	t.Run("rejects projector only", func(t *testing.T) {
		models, source := t.TempDir(), t.TempDir()
		proj := writeModelFixture(t, source, "Qwen3-VL-Reranker-2B.mmproj-f16.gguf", "projector")
		if _, err := ImportLocalModel(t.Context(), models, SlotRerank, []string{proj}); err == nil || !strings.Contains(err.Error(), "mmproj") {
			t.Fatalf("expected mmproj-only error, got %v", err)
		}
	})
}

func TestImportedModelsShareOnlyIdenticalFiles(t *testing.T) {
	dir, first, second := t.TempDir(), t.TempDir(), t.TempDir()
	for _, source := range []string{first, second} {
		writeModelFixture(t, source, "mmproj.gguf", "shared vision data")
	}
	embed, err := ImportLocalModel(t.Context(), dir, SlotEmbed, []string{writeModelFixture(t, first, "model.gguf", "embedding data")})
	if err != nil {
		t.Fatal(err)
	}
	rerank, err := ImportLocalModel(t.Context(), dir, SlotRerank, []string{writeModelFixture(t, second, "model.gguf", "reranking data")})
	if err != nil {
		t.Fatal(err)
	}
	if embed.Filename == rerank.Filename || embed.Projector != rerank.Projector {
		t.Fatalf("same-name files not isolated: embed=%+v rerank=%+v", embed, rerank)
	}
	if err := RemoveLocalModel(dir, rerank, embed.Filename, embed.Projector); err != nil {
		t.Fatal(err)
	}
	if !InspectLocalModel(dir, embed).Ready {
		t.Fatal("removing rerank also removed the shared projector")
	}
	status := InspectLocalModel(dir, rerank)
	if status.Ready || len(status.Missing) != 1 || status.Missing[0] != rerank.Filename {
		t.Fatalf("removed model status = %+v", status)
	}
	if _, exists := readVerifiedReceipts(dir)[rerank.Filename]; exists {
		t.Fatal("receipt for removed file still exists")
	}
}

func TestImportLocalModelFailureLeavesNoPublishedFiles(t *testing.T) {
	dir, source := t.TempDir(), t.TempDir()
	weights := writeModelFixture(t, source, "weights.gguf", "w")
	invalid := filepath.Join(source, "mmproj-missing.gguf")
	if _, err := ImportLocalModel(t.Context(), dir, SlotEmbed, []string{weights, invalid}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("import error = %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("failed import left files: %v, %v", entries, err)
	}
}

func TestDownloadCustomModelMirrors(t *testing.T) {
	const repo = "owner/repo"
	weights, projector := "gguf/model.gguf", "gguf/mmproj-model.gguf"
	weightPayload, projectionPayload := "weights", "projector"
	sum := sha256.Sum256([]byte(weightPayload))
	sha := hex.EncodeToString(sum[:])
	for _, mirror := range []searchMirrorFixture{
		{mode: MirrorModelScope, host: "modelscope.cn", list: "/api/v1/models/owner/repo/repo/files?Recursive=True", files: "/models/owner/repo/resolve/master/"},
		{mode: MirrorHFMirror, host: "hf-mirror.com", list: "/api/models/owner/repo/tree/main?recursive=true", files: "/owner/repo/resolve/main/"},
		{mode: MirrorCustom, host: "cdn.example", list: "/mirror/api/models/owner/repo/tree/main?recursive=true", files: "/mirror/owner/repo/resolve/main/"},
		{mode: MirrorHuggingFace, host: "huggingface.co", list: "/api/models/owner/repo/tree/main?recursive=true", files: "/owner/repo/resolve/main/", token: "test-access-token"},
	} {
		t.Run(string(mirror.mode), func(t *testing.T) {
			var requests []string
			client := &http.Client{Transport: handlerTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				uri := r.URL.RequestURI()
				requests = append(requests, uri)
				authorization := ""
				if mirror.token != "" {
					authorization = "Bearer " + mirror.token
				}
				if r.URL.Host != mirror.host || r.Header.Get("Authorization") != authorization {
					t.Fatalf("unexpected destination or credentials for %s", r.URL.Host)
				}
				switch uri {
				case mirror.list:
					if mirror.mode == MirrorModelScope {
						fmt.Fprintf(w, `{"Data":{"Files":[{"Path":%q,"Type":"blob","Size":7,"Sha256":%q},{"Path":%q,"Size":9},{"Path":"README.md"}]}}`, weights, sha, projector)
					} else {
						fmt.Fprintf(w, `[{"path":"gguf","type":"directory"},{"path":%q,"type":"file","size":123,"lfs":{"oid":%q,"size":7}},{"path":%q,"type":"file","size":9}]`, weights, sha, projector)
					}
				case mirror.files + weights:
					io.WriteString(w, weightPayload)
				case mirror.files + projector:
					io.WriteString(w, projectionPayload)
				default:
					t.Fatalf("unexpected request %s", uri)
				}
			})}}
			dir := t.TempDir()
			var progress DownloadProgress
			spec, err := DownloadCustomModel(t.Context(), client, dir, SlotEmbed, repo, mirror.mode, "https://cdn.example/mirror/", mirror.token, func(p DownloadProgress) { progress = p })
			if err != nil || !InspectLocalModel(dir, spec).Ready || spec.Repo != repo ||
				spec.Filename != "model.gguf" || spec.Projector != "mmproj-model.gguf" {
				t.Fatalf("download = %+v, %v, requests %v", spec, err, requests)
			}
			if len(requests) != 3 || progress.Stage != "done" || progress.AssetID != SlotEmbed || progress.BytesDone != 16 || progress.BytesTotal != 16 {
				t.Fatalf("requests = %v, progress = %+v", requests, progress)
			}
		})
	}
}

type searchMirrorFixture struct {
	mode                     MirrorMode
	host, list, files, token string
}

func TestDownloadCustomModelExplicitFileAndMissingToken(t *testing.T) {
	var fileRequests int
	client := &http.Client{Transport: handlerTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.String() {
		case "https://hf-mirror.com/api/models/owner/repo/tree/main?recursive=true":
			// Mirrors without a tree API still allow explicit single-file downloads.
			w.WriteHeader(http.StatusNotFound)
		case "https://hf-mirror.com/owner/repo/resolve/main/nested/model%20one.gguf":
			fileRequests++
			io.WriteString(w, "weight")
		default:
			t.Fatalf("unexpected file URL %s", r.URL.String())
		}
	})}}
	dir := t.TempDir()
	if _, err := DownloadCustomModel(t.Context(), client, dir, SlotEmbed, "owner/repo", MirrorHuggingFace, "", " ", nil); err == nil || err.Error() != HFTokenRequiredMessage || fileRequests != 0 {
		t.Fatalf("missing token: requests=%d err=%v", fileRequests, err)
	}
	if _, err := DownloadCustomModel(t.Context(), client, dir, SlotEmbed, " ", MirrorModelScope, "", "", nil); err == nil || fileRequests != 0 {
		t.Fatalf("empty model: requests=%d err=%v", fileRequests, err)
	}
	spec, err := DownloadCustomModel(t.Context(), client, dir, SlotRerank, "owner/repo/nested/model one.gguf", MirrorHFMirror, "", "", nil)
	if err != nil || fileRequests != 1 || spec.Filename != "model one.gguf" || spec.Projector != "" {
		t.Fatalf("explicit file: requests=%d spec=%+v err=%v", fileRequests, spec, err)
	}
}

func TestDownloadCustomModelInfixProjectorAndExplicitPairing(t *testing.T) {
	const repo = "mradermacher/Qwen3-VL-Reranker-2B-GGUF"
	listing := `[
		{"path":"Qwen3-VL-Reranker-2B.IQ4_XS.gguf","type":"file","size":6},
		{"path":"Qwen3-VL-Reranker-2B.Q4_K_M.gguf","type":"file","size":6},
		{"path":"Qwen3-VL-Reranker-2B.mmproj-Q8_0.gguf","type":"file","size":8},
		{"path":"Qwen3-VL-Reranker-2B.mmproj-f16.gguf","type":"file","size":9}
	]`
	client := &http.Client{Transport: handlerTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/models/" + repo + "/tree/main":
			io.WriteString(w, listing)
		case "/" + repo + "/resolve/main/Qwen3-VL-Reranker-2B.IQ4_XS.gguf":
			io.WriteString(w, "iq4_xs")
		case "/" + repo + "/resolve/main/Qwen3-VL-Reranker-2B.Q4_K_M.gguf":
			io.WriteString(w, "q4_k_m")
		case "/" + repo + "/resolve/main/Qwen3-VL-Reranker-2B.mmproj-f16.gguf":
			io.WriteString(w, "projector")
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
		}
	})}}

	// Repo-only download recognizes infix .mmproj- and prefers f16 over Q8_0.
	dirRepo := t.TempDir()
	specRepo, err := DownloadCustomModel(t.Context(), client, dirRepo, SlotRerank, repo, MirrorHFMirror, "", "", nil)
	if err != nil || specRepo.Filename != "Qwen3-VL-Reranker-2B.IQ4_XS.gguf" ||
		specRepo.Projector != "Qwen3-VL-Reranker-2B.mmproj-f16.gguf" || !InspectLocalModel(dirRepo, specRepo).Ready {
		t.Fatalf("repo download = %+v, %v", specRepo, err)
	}

	// Explicit quant file also pairs the repo's matching mmproj projector automatically.
	dirFile := t.TempDir()
	specFile, err := DownloadCustomModel(t.Context(), client, dirFile, SlotRerank, repo+"/Qwen3-VL-Reranker-2B.Q4_K_M.gguf", MirrorHFMirror, "", "", nil)
	if err != nil || specFile.Filename != "Qwen3-VL-Reranker-2B.Q4_K_M.gguf" ||
		specFile.Projector != "Qwen3-VL-Reranker-2B.mmproj-f16.gguf" || InspectLocalModel(dirFile, specFile).MissingProjector() {
		t.Fatalf("explicit quant download = %+v, %v", specFile, err)
	}

	// Pointing directly to an infix mmproj file is rejected as a main weight path.
	if _, err := DownloadCustomModel(t.Context(), client, dirFile, SlotRerank, repo+"/Qwen3-VL-Reranker-2B.mmproj-f16.gguf", MirrorHFMirror, "", "", nil); err == nil {
		t.Fatal("infix mmproj file should be rejected when entered as main weights")
	}
}

func TestSelectProjectorDisambiguatesModelsAndPrecision(t *testing.T) {
	candidates := []string{
		"Qwen3-VL-Embedding-2B.mmproj-f16.gguf",
		"Qwen3-VL-Reranker-2B.mmproj-Q8_0.gguf",
		"Qwen3-VL-Reranker-2B.mmproj-f16.gguf",
	}
	if got := selectProjector("Qwen3-VL-Reranker-2B.IQ4_XS.gguf", candidates); got != "Qwen3-VL-Reranker-2B.mmproj-f16.gguf" {
		t.Fatalf("selected projector = %q, want Qwen3-VL-Reranker-2B.mmproj-f16.gguf", got)
	}
	if got := selectProjector("Qwen3-VL-Embedding-2B.Q4_K_M.gguf", candidates); got != "Qwen3-VL-Embedding-2B.mmproj-f16.gguf" {
		t.Fatalf("selected projector = %q, want Qwen3-VL-Embedding-2B.mmproj-f16.gguf", got)
	}
}

func TestLocalRuntimeRerankRequiresProjectorAndTranslatesMMProjError(t *testing.T) {
	runtimeDir, modelsDir := t.TempDir(), t.TempDir()
	bin := filepath.Join(runtimeDir, ServerBinaryName())
	t.Setenv("LIGHTDESK_LLAMA_SERVER", bin)
	if err := os.WriteFile(bin, []byte("fixture"), 0755); err != nil {
		t.Fatal(err)
	}
	writeModelFixture(t, modelsDir, "embed.gguf", "embedding weights")
	writeModelFixture(t, modelsDir, "rerank.gguf", "reranker weights")
	cfg := Config{
		Mode:          ModeLocal,
		Embed:         LocalModelSpec{Filename: "embed.gguf"},
		RerankEnabled: true,
		Rerank:        LocalModelSpec{Filename: "rerank.gguf"},
		Accel:         AccelAuto,
	}
	rt, err := LoadLocalRuntime(t.Context(), runtimeDir, modelsDir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if _, err := rt.Rerank(t.Context(), "sunset", [][]byte{[]byte("jpeg")}); err == nil || !strings.Contains(err.Error(), "mmproj") {
		t.Fatalf("rerank without projector should explain missing mmproj, got %v", err)
	}

	proc := &modelProcess{addr: "http://mock.local", key: "k"}
	client := &http.Client{Transport: handlerTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"message":"multimodal rerank input requires --mmproj"}}`)
	})}}
	err = proc.request(t.Context(), client, "/v1/rerank", map[string]any{"query": "q"}, nil)
	if err == nil || !strings.Contains(err.Error(), "视觉投影文件") {
		t.Fatalf("expected friendly mmproj error message, got %v", err)
	}

	templateClient := &http.Client{Transport: handlerTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"message":"multimodal rerank input requires a model with a rerank chat template"}}`)
	})}}
	err = proc.request(t.Context(), templateClient, "/v1/rerank", map[string]any{"query": "q"}, nil)
	if err == nil || !strings.Contains(err.Error(), "tokenizer.chat_template.rerank") {
		t.Fatalf("expected friendly rerank template error message, got %v", err)
	}
}

func buildGGUFHeaderFixture(t *testing.T, kvs map[string]string) string {
	t.Helper()
	var gguf bytes.Buffer
	gguf.WriteString("GGUF")
	writeUint := func(value any) {
		t.Helper()
		if err := binary.Write(&gguf, binary.LittleEndian, value); err != nil {
			t.Fatal(err)
		}
	}
	writeString := func(value string) {
		writeUint(uint64(len(value)))
		gguf.WriteString(value)
	}
	writeUint(uint32(3))
	writeUint(uint64(0))
	writeUint(uint64(len(kvs)))
	for k, v := range kvs {
		writeString(k)
		writeUint(uint32(8))
		writeString(v)
	}
	return gguf.String()
}

func TestInspectLocalSlotAndRuntimeDetectMissingRerankTemplate(t *testing.T) {
	runtimeDir, modelsDir := t.TempDir(), t.TempDir()
	bin := filepath.Join(runtimeDir, ServerBinaryName())
	t.Setenv("LIGHTDESK_LLAMA_SERVER", bin)
	if err := os.WriteFile(bin, []byte("fixture"), 0755); err != nil {
		t.Fatal(err)
	}

	withoutTemplate := buildGGUFHeaderFixture(t, map[string]string{
		"general.architecture":   "qwen3vl",
		"tokenizer.chat_template": "{{ messages }}",
	})
	withLongTemplate := buildGGUFHeaderFixture(t, map[string]string{
		"general.architecture":           "qwen3vl",
		"tokenizer.chat_template.rerank": strings.Repeat(" ", 1200) + "<Query>: {{ query }}<Document>: {{ document }}",
	})
	writeModelFixture(t, modelsDir, "embed.gguf", withoutTemplate)
	writeModelFixture(t, modelsDir, "rerank-missing.gguf", withoutTemplate)
	writeModelFixture(t, modelsDir, "rerank-valid.gguf", withLongTemplate)
	writeModelFixture(t, modelsDir, "mmproj-rerank.gguf", "projector")

	embedStatus := InspectLocalSlot(modelsDir, SlotEmbed, LocalModelSpec{Filename: "embed.gguf", Projector: "mmproj-rerank.gguf"})
	if !embedStatus.Ready || embedStatus.IncompatibleReranker() {
		t.Fatalf("embed slot should not require rerank template: %+v", embedStatus)
	}

	badSpec := LocalModelSpec{Filename: "rerank-missing.gguf", Projector: "mmproj-rerank.gguf"}
	badStatus := InspectLocalSlot(modelsDir, SlotRerank, badSpec)
	if !badStatus.Ready || !badStatus.IncompatibleReranker() {
		t.Fatalf("reranker GGUF without tokenizer.chat_template.rerank should be flagged: %+v", badStatus)
	}

	goodSpec := LocalModelSpec{Filename: "rerank-valid.gguf", Projector: "mmproj-rerank.gguf"}
	goodStatus := InspectLocalSlot(modelsDir, SlotRerank, goodSpec)
	if !goodStatus.Ready || goodStatus.IncompatibleReranker() {
		t.Fatalf("reranker GGUF with tokenizer.chat_template.rerank should pass: %+v", goodStatus)
	}

	rt, err := LoadLocalRuntime(t.Context(), runtimeDir, modelsDir, Config{
		Mode:          ModeLocal,
		Embed:         LocalModelSpec{Filename: "embed.gguf", Projector: "mmproj-rerank.gguf"},
		RerankEnabled: true,
		Rerank:        badSpec,
		Accel:         AccelAuto,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if _, err := rt.Rerank(t.Context(), "sunset", [][]byte{[]byte("jpeg")}); err == nil || !strings.Contains(err.Error(), "tokenizer.chat_template.rerank") {
		t.Fatalf("rerank with incompatible GGUF should fail fast with clear error, got %v", err)
	}
}

func TestDownloadCustomModelResumesProjectorWithoutDownloadingWeightsAgain(t *testing.T) {
	dir := t.TempDir()
	var weights, projector int
	client := &http.Client{Transport: handlerTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/models/owner/repo/tree/main":
			io.WriteString(w, `[{"path":"model.gguf","size":7},{"path":"mmproj-model.gguf","size":9}]`)
		case "/owner/repo/resolve/main/model.gguf":
			weights++
			io.WriteString(w, "weights")
		case "/owner/repo/resolve/main/mmproj-model.gguf":
			projector++
			if projector == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			io.WriteString(w, "projector")
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	})}}
	download := func() (LocalModelSpec, error) {
		return DownloadCustomModel(t.Context(), client, dir, SlotEmbed, "owner/repo", MirrorHFMirror, "", "", nil)
	}
	if _, err := download(); err == nil {
		t.Fatal("projector failure should fail the slot download")
	}
	if _, err := os.Stat(filepath.Join(dir, "model.gguf")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("weights published before the projector completed: %v", err)
	}
	spec, err := download()
	if err != nil || weights != 1 || projector != 2 || !InspectLocalModel(dir, spec).Ready {
		t.Fatalf("retry = %+v, %v, weights requests=%d projector requests=%d", spec, err, weights, projector)
	}
}

func TestDownloadCustomModelReportsHFAccessDenied(t *testing.T) {
	client := &http.Client{Transport: handlerTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})}}
	if _, err := DownloadCustomModel(t.Context(), client, t.TempDir(), SlotEmbed, "owner/repo", MirrorHuggingFace, "", "bad-token", nil); !errors.Is(err, ErrHFAccess) {
		t.Fatalf("expected token or access error, got %v", err)
	}
}

func TestDownloadCustomModelDirectLinkResumes(t *testing.T) {
	const payload = "weight binary payload"
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var requests int
	client := &http.Client{Transport: handlerTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Host != "download.example" || r.URL.RawQuery != "download=1" || r.Header.Get("Authorization") != "Bearer fixture-token" {
			t.Fatalf("unexpected direct URL or missing headers: %s", r.URL)
		}
		if requests == 1 {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			io.WriteString(w, payload[:7])
			return
		}
		if r.Header.Get("Range") != "bytes=7-" {
			t.Fatalf("resume Range = %q", r.Header.Get("Range"))
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes 7-%d/%d", len(payload)-1, len(payload)))
		w.WriteHeader(http.StatusPartialContent)
		io.WriteString(w, payload[7:])
	})}}
	download := func(ctx context.Context, report func(DownloadProgress)) (LocalModelSpec, error) {
		return DownloadCustomModel(ctx, client, dir, SlotEmbed, "https://download.example/model.gguf?download=1", MirrorHuggingFace, "", "fixture-token", report)
	}
	if _, err := download(ctx, func(p DownloadProgress) {
		if p.BytesDone > 0 {
			cancel()
		}
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted download = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "model.gguf")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial model was published: %v", err)
	}
	spec, err := download(t.Context(), nil)
	if err != nil || spec.Filename != "model.gguf" || spec.Projector != "" || spec.SizeBytes != int64(len(payload)) {
		t.Fatalf("resumed download = %+v, %v", spec, err)
	}
	data, err := os.ReadFile(filepath.Join(dir, spec.Filename))
	if err != nil || string(data) != payload {
		t.Fatalf("resumed file = %q, %v", data, err)
	}
}

type handlerTransport struct {
	handler http.Handler
}

func (h handlerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

func TestResumableDownloadAndSHA256Verification(t *testing.T) {
	payload := bytes.Repeat([]byte("lightdesk-gguf-chunk-"), 2048)
	sum := sha256.Sum256(payload)
	expectedSHA := hex.EncodeToString(sum[:])

	var sawRange bool
	client := &http.Client{
		Transport: handlerTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
				sawRange = true
				startStr := strings.TrimSuffix(strings.TrimPrefix(rng, "bytes="), "-")
				start, err := strconv.Atoi(startStr)
				if err != nil || start < 0 || start > len(payload) {
					http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
					return
				}
				w.Header().Set("Content-Length", strconv.Itoa(len(payload)-start))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(payload[start:])
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			_, _ = w.Write(payload)
		})},
	}

	dest := filepath.Join(t.TempDir(), "model.gguf")
	// Seed half of the file in .part to verify Range resume.
	half := len(payload) / 2
	if err := os.WriteFile(dest+".part", payload[:half], 0644); err != nil {
		t.Fatal(err)
	}
	gotSHA, err := DownloadFile(t.Context(), client, []string{"http://mock.local/model.gguf"}, dest, expectedSHA, int64(len(payload)), nil)
	if err != nil {
		t.Fatalf("DownloadFile failed: %v", err)
	}
	if !sawRange {
		t.Fatal("expected HTTP Range request to resume partial download")
	}
	if gotSHA != expectedSHA {
		t.Fatalf("sha mismatch: got %s want %s", gotSHA, expectedSHA)
	}
	gotData, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(gotData, payload) {
		t.Fatalf("downloaded payload mismatch: err=%v len=%d", err, len(gotData))
	}

	// Mismatched SHA should fail and delete partial file.
	badDest := filepath.Join(t.TempDir(), "bad.gguf")
	if _, err := DownloadFile(t.Context(), client, []string{"http://mock.local/bad.gguf"}, badDest, strings.Repeat("0", 64), int64(len(payload)), nil); err == nil {
		t.Fatal("expected SHA-256 mismatch error")
	}
}

func TestRuntimeArchiveExtraction(t *testing.T) {
	// Test tar.gz extraction
	tarDir := t.TempDir()
	tarPath := filepath.Join(tarDir, "runtime.tar.gz")
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	binContent := []byte("#!/bin/sh\necho ok\n")
	for _, entry := range []struct {
		name string
		data []byte
		mode int64
	}{
		{"build/bin/" + ServerBinaryName(), binContent, 0755},
		{"build/bin/libllama.dylib", []byte("dylib"), 0644},
		{"build/bin/README.txt", []byte("ignored"), 0644},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: entry.name, Size: int64(len(entry.data)), Mode: entry.mode}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(entry.data); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	if err := os.WriteFile(tarPath, buf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	outTar := filepath.Join(tarDir, "out-tar")
	if err := os.MkdirAll(outTar, 0755); err != nil {
		t.Fatal(err)
	}
	if err := extractRuntimeTarGz(tarPath, outTar); err != nil {
		t.Fatal(err)
	}
	if _, ok := FindInstalledRuntime(outTar); !ok {
		t.Fatal("tar.gz extraction did not produce llama-server")
	}
	if _, err := os.Stat(filepath.Join(outTar, "README.txt")); !os.IsNotExist(err) {
		t.Fatal("non-runtime README.txt should not have been extracted")
	}

	// Test zip extraction
	zipPath := filepath.Join(tarDir, "runtime.zip")
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	w, err := zw.Create("nested/" + ServerBinaryName())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(binContent)
	zw.Close()
	if err := os.WriteFile(zipPath, zbuf.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	outZip := filepath.Join(tarDir, "out-zip")
	if err := os.MkdirAll(outZip, 0755); err != nil {
		t.Fatal(err)
	}
	if err := extractRuntimeZip(zipPath, outZip); err != nil {
		t.Fatal(err)
	}
	if _, ok := FindInstalledRuntime(outZip); !ok {
		t.Fatal("zip extraction did not produce llama-server")
	}
}

func TestLocalRuntimeIndexVersionIndependentOfBinaryAndRerank(t *testing.T) {
	runtimeDir, modelsDir := t.TempDir(), t.TempDir()
	bin := filepath.Join(runtimeDir, ServerBinaryName())
	t.Setenv("LIGHTDESK_LLAMA_SERVER", bin)
	if err := os.WriteFile(bin, []byte("v1-binary"), 0755); err != nil {
		t.Fatal(err)
	}
	writeModelFixture(t, modelsDir, "embed.gguf", "embedding weights")
	writeModelFixture(t, modelsDir, "rerank.gguf", "reranker weights")
	writeModelFixture(t, modelsDir, "alternate.gguf", "another reranker")
	writeModelFixture(t, modelsDir, "mmproj-rerank.gguf", "reranker vision")
	cfg := Config{Mode: ModeLocal, Embed: LocalModelSpec{Filename: "embed.gguf"}, Accel: AccelAuto}
	rt, err := LoadLocalRuntime(t.Context(), runtimeDir, modelsDir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if rt.SupportsRerank() || rt.cfg.Embedding.Projector.Path != "" {
		t.Fatal("standalone recall model should load without a projector or reranker")
	}
	version := rt.IndexVersion()
	if version == "" {
		t.Fatal("expected non-empty runtime index version")
	}
	for _, rr := range []LocalModelSpec{
		{Filename: "rerank.gguf", Projector: "mmproj-rerank.gguf"},
		{Filename: "alternate.gguf"},
		{},
	} {
		enabled := rr.Filename != ""
		if err := rt.ReconfigureRerank(t.Context(), runtimeDir, modelsDir, enabled, rr); err != nil {
			t.Fatal(err)
		}
		if rt.SupportsRerank() != enabled || rt.IndexVersion() != version {
			t.Fatalf("rerank state = %t, index version = %s", rt.SupportsRerank(), rt.IndexVersion())
		}
		if enabled && filepath.Base(rt.cfg.Reranker.Weights.Path) != rr.Filename {
			t.Fatalf("active reranker = %+v", rt.cfg.Reranker)
		}
	}

	if err := os.WriteFile(bin, []byte("updated-binary"), 0755); err != nil {
		t.Fatal(err)
	}
	cfg.RerankEnabled = true
	cfg.Rerank = LocalModelSpec{Filename: "rerank.gguf", Projector: "mmproj-rerank.gguf"}
	updated, err := LoadLocalRuntime(t.Context(), runtimeDir, modelsDir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer updated.Close()
	if updated.IndexVersion() != version || !updated.SupportsRerank() {
		t.Fatalf("updated runtime identity = %s, rerank = %t", updated.IndexVersion(), updated.SupportsRerank())
	}
}

func TestLocalRuntimeUsesGGUFEmbeddingDimensions(t *testing.T) {
	runtimeDir, modelsDir := t.TempDir(), t.TempDir()
	bin := filepath.Join(runtimeDir, ServerBinaryName())
	t.Setenv("LIGHTDESK_LLAMA_SERVER", bin)
	if err := os.WriteFile(bin, []byte("fixture"), 0755); err != nil {
		t.Fatal(err)
	}
	var gguf bytes.Buffer
	gguf.WriteString("GGUF")
	writeUint := func(value any) {
		t.Helper()
		if err := binary.Write(&gguf, binary.LittleEndian, value); err != nil {
			t.Fatal(err)
		}
	}
	writeString := func(value string) {
		writeUint(uint64(len(value)))
		gguf.WriteString(value)
	}
	writeUint(uint32(3))
	writeUint(uint64(0))
	writeUint(uint64(4))
	writeString("qwen3vl.embedding_length")
	writeUint(uint32(4))
	writeUint(uint32(4096))
	writeString("tokenizer.ggml.tokens")
	writeUint(uint32(9))
	writeUint(uint32(8))
	writeUint(uint64(2))
	writeString("token1")
	writeString("token2")
	writeString("general.architecture")
	writeUint(uint32(8))
	writeString("qwen3vl")
	writeString("qwen3vl.embedding_length_out")
	writeUint(uint32(4))
	writeUint(uint32(768))
	writeModelFixture(t, modelsDir, "embed.gguf", gguf.String())

	spec := LocalModelSpec{Filename: "embed.gguf"}
	rt, err := LoadLocalRuntime(t.Context(), runtimeDir, modelsDir, Config{Embed: spec})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if rt.Dimensions() != 768 || rt.IndexVersion() == "" {
		t.Fatalf("dimensions = %d, runtime index = %s", rt.Dimensions(), rt.IndexVersion())
	}
}

func TestRemoteBackendAndProbe(t *testing.T) {
	client := &http.Client{
		Transport: handlerTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/embeddings":
				if r.Header.Get("Authorization") != "Bearer secret-key" {
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
				vec := make([]float32, 768)
				vec[0] = 1
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": []map[string]any{{"index": 0, "embedding": vec}},
				})
			case "/v1/rerank":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"results": []map[string]any{
						{"index": 1, "relevance_score": 0.91},
						{"index": 0, "relevance_score": 0.12},
					},
				})
			default:
				http.NotFound(w, r)
			}
		})},
	}

	cfg := RemoteConfig{
		BaseURL:       "http://127.0.0.1:11434/v1",
		APIKey:        "secret-key",
		EmbedModel:    "siglip2-base",
		RerankEnabled: true,
		RerankModel:   "rerank-2b",
	}
	probe, err := testRemoteWithClient(t.Context(), cfg, client)
	if err != nil {
		t.Fatalf("TestRemote failed: %v", err)
	}
	if probe.Dimensions != 768 {
		t.Fatalf("probe dims = %d, want 768", probe.Dimensions)
	}
	cfg.Dimensions = probe.Dimensions
	backend, err := NewRemoteBackend(cfg)
	if err != nil {
		t.Fatal(err)
	}
	backend.client = client
	defer backend.Close()
	if backend.Dimensions() != 768 || !backend.SupportsRerank() {
		t.Fatalf("unexpected backend dims=%d rerank=%v", backend.Dimensions(), backend.SupportsRerank())
	}
	scores, err := backend.Rerank(t.Context(), "sunset", [][]byte{[]byte("a"), []byte("b")})
	if err != nil || len(scores) != 2 || scores[0] != 0.12 || scores[1] != 0.91 {
		t.Fatalf("remote rerank failed: scores=%v err=%v", scores, err)
	}

	if !IsLocalNetworkURL("http://127.0.0.1:11434/v1") || !IsLocalNetworkURL("http://192.168.1.50:8080/v1") {
		t.Fatal("local URLs misclassified as public")
	}
	if IsLocalNetworkURL("https://api.openai.com/v1") {
		t.Fatal("public URL misclassified as local")
	}
}
