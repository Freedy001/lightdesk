package search

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"os"
	"slices"
	"testing"
	"time"

	"lightdesk/internal/server/platform"
)

func TestModelPayloadsAndResultMapping(t *testing.T) {
	body, err := json.Marshal(embeddingRequest("", []byte("pixels")))
	if err != nil {
		t.Fatal(err)
	}
	var request struct {
		Input []struct {
			Content []struct {
				Type  string               `json:"type"`
				Text  string               `json:"text"`
				Image struct{ URL string } `json:"image_url"`
			}
		}
	}
	if err := json.Unmarshal(body, &request); err != nil {
		t.Fatal(err)
	}
	content := request.Input[0].Content
	if len(content) != 3 || content[1].Type != "image_url" || content[1].Image.URL != "data:image/jpeg;base64,cGl4ZWxz" ||
		content[2].Text != embedSuffix {
		t.Fatalf("unexpected multimodal embedding payload: %s", body)
	}
	var results []rerankScore
	if err := json.Unmarshal([]byte(`[{"index":1,"relevance_score":0.92},{"index":0,"relevance_score":0.05}]`), &results); err != nil {
		t.Fatal(err)
	}
	scores, err := orderScores(results, 2)
	if err != nil || scores[0] != 0.05 || scores[1] != 0.92 {
		t.Fatalf("response should map to input positions: %v, %v", scores, err)
	}
	results[0] = results[1]
	if _, err := orderScores(results, 2); err == nil {
		t.Fatal("duplicate response index accepted")
	}
}

func TestManualIndexEmbeddingAtCriticalMemoryPressure(t *testing.T) {
	ctx := t.Context()
	model := newRuntime(runtimeConfig{Dimensions: 2})
	defer model.Close()
	model.client.Transport = handlerTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"data":[{"index":0,"embedding":[1,0]}]}`)
	})}
	done := make(chan struct{})
	close(done)
	embed := &modelProcess{addr: "http://model.invalid", done: done}
	model.embed, model.rerank = embed, &modelProcess{done: done}
	finish := model.beginManualIndex(ctx)
	doTrim := model.SetPressure(platform.MemoryCritical)
	doTrim(ctx)
	if model.embed != embed || model.rerank != nil {
		t.Fatal("critical pressure should keep the manual index embedder and unload the reranker")
	}
	embed.done = make(chan struct{})
	if _, err := model.Embed(ctx, "日落", nil); err == nil {
		close(embed.done)
		t.Fatal("ordinary embeddings should remain blocked at critical memory pressure")
	}
	values, err := model.embedding(ctx, "", []byte("pixels"), true)
	close(embed.done)
	finish()
	if err != nil || !slices.Equal(values, []float32{1, 0}) {
		t.Fatalf("manual index embedding should succeed at critical pressure: values=%v err=%v", values, err)
	}
	if model.embed != nil {
		t.Fatal("the embedder should be unloaded once manual indexing ends at critical pressure")
	}
}

func TestLocalModelPack(t *testing.T) {
	dir := os.Getenv("LIGHTDESK_TEST_MODEL_PACK")
	if dir == "" {
		t.Skip("set LIGHTDESK_TEST_MODEL_PACK to a prepared model directory")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	model, err := LoadRuntime(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer model.Close()
	pixels := func(col color.RGBA) []byte {
		canvas := image.NewRGBA(image.Rect(0, 0, 384, 256))
		for y := range 256 {
			for x := range 384 {
				canvas.SetRGBA(x, y, col)
			}
		}
		var buffer bytes.Buffer
		if err := jpeg.Encode(&buffer, canvas, nil); err != nil {
			t.Fatal(err)
		}
		return buffer.Bytes()
	}
	red, blue := pixels(color.RGBA{R: 210, G: 20, B: 30, A: 255}), pixels(color.RGBA{R: 25, G: 40, B: 210, A: 255})
	query := "红色背景"
	var imageVectors [][]float32
	for _, input := range []struct {
		text string
		jpeg []byte
	}{{text: query}, {jpeg: red}, {jpeg: blue}} {
		start := time.Now()
		got, err := model.Embed(ctx, input.text, input.jpeg)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := unitVector(got, model.Dimensions()); err != nil {
			t.Fatal(err)
		}
		if input.jpeg != nil {
			imageVectors = append(imageVectors, got)
		}
		t.Logf("embedding returned %d dimensions in %s", len(got), time.Since(start).Round(time.Millisecond))
	}
	if slices.Equal(imageVectors[0], imageVectors[1]) {
		t.Fatal("distinct images returned the same vector")
	}
	start := time.Now()
	scores, err := model.Rerank(ctx, query, [][]byte{blue, red})
	if err != nil {
		t.Fatal(err)
	}
	if scores[0] == scores[1] {
		t.Fatalf("distinct images returned the same score: %v", scores)
	}
	t.Logf("reranked two images in %s, scores %v", time.Since(start).Round(time.Millisecond), scores)
	model.SetPressure(platform.MemoryWarning)(ctx)
	if model.embed != nil || model.rerank == nil {
		t.Fatal("memory warning did not trim to one model")
	}
	model.SetPressure(platform.MemoryCritical)(ctx)
	if model.embed != nil || model.rerank != nil {
		t.Fatal("critical pressure did not release the model")
	}
}
