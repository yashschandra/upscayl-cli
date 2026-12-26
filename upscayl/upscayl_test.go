package upscayl

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mockHTTP(t *testing.T, respond func(*http.Request) (*http.Response, error)) {
	t.Helper()
	oldClient := http.DefaultClient
	http.DefaultClient = &http.Client{Transport: roundTripFunc(respond)}
	t.Cleanup(func() { http.DefaultClient = oldClient })
}

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(strings.NewReader(body))}
}

func testResources(t *testing.T) (string, string) {
	t.Helper()
	oldRoot, oldModels, oldBinary, oldOutput := rootDir, modelsPath, binaryPath, defaultOutputPath
	t.Cleanup(func() {
		rootDir, modelsPath, binaryPath, defaultOutputPath = oldRoot, oldModels, oldBinary, oldOutput
	})
	rootDir = t.TempDir()
	modelsPath = filepath.Join(rootDir, "models")
	binaryPath = filepath.Join(rootDir, "bin", "upscayl bin")
	defaultOutputPath = filepath.Join(rootDir, "output")
	if err := os.MkdirAll(modelsPath, 0755); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".bin", ".param"} {
		if err := os.WriteFile(filepath.Join(modelsPath, defaultModel+ext), []byte("model"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(binaryPath), 0755); err != nil {
		t.Fatal(err)
	}
	argsPath := filepath.Join(rootDir, "args.txt")
	t.Setenv("UPSCAYL_TEST_ARGS", argsPath)
	if err := os.WriteFile(binaryPath, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$UPSCAYL_TEST_ARGS\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	return rootDir, argsPath
}

func readArgs(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func TestUpscaylRejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name  string
		input Input
		want  string
	}{
		{"missing input", Input{}, "input path or url not set"},
		{"both inputs", Input{ImagePath: "a.png", ImageURL: "https://example.com/a.png"}, "only 1 of the input allowed"},
		{"invalid URL extension", Input{ImageURL: "https://example.com/a.txt"}, "invalid extension in url"},
		{"malformed URL", Input{ImageURL: "://bad.png"}, "missing protocol scheme"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path, err := Upscayl(tc.input)
			if err == nil || !strings.Contains(err.Error(), tc.want) || path != "" {
				t.Fatalf("Upscayl(%+v) = %q, %v; want error containing %q", tc.input, path, err, tc.want)
			}
		})
	}
}

func TestDownload(t *testing.T) {
	mockHTTP(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/missing" {
			return response(http.StatusNotFound, "missing"), nil
		}
		return response(http.StatusOK, "image bytes"), nil
	})

	path := filepath.Join(t.TempDir(), "image.png")
	if err := download("https://example.test/image.png", path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "image bytes" {
		t.Fatalf("downloaded %q, %v", data, err)
	}
	missingPath := filepath.Join(t.TempDir(), "missing")
	if err := download("https://example.test/missing", missingPath); err == nil || !strings.Contains(err.Error(), "Not Found") {
		t.Fatalf("missing download error = %v", err)
	}
	if isFileExist(missingPath) {
		t.Fatal("failed download created a file")
	}
}

func TestDownloadModelReusesExistingFiles(t *testing.T) {
	root, _ := testResources(t)
	requests := 0
	mockHTTP(t, func(r *http.Request) (*http.Response, error) {
		requests++
		return response(http.StatusOK, r.URL.Path), nil
	})
	if err := Download("custom"); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".bin", ".param"} {
		if !isFileExist(filepath.Join(root, "models", "custom"+ext)) {
			t.Fatalf("custom%s was not downloaded", ext)
		}
	}
	if err := Download("custom"); err != nil {
		t.Fatal(err)
	}
	if requests != 2 {
		t.Fatalf("HTTP requests = %d; want one per model file", requests)
	}
}

func TestUpscaylImageArguments(t *testing.T) {
	root, argsPath := testResources(t)
	inputPath := filepath.Join(root, "input image.png")
	outputPath := filepath.Join(root, "output image.png")
	gpu, tile := 2, 64
	got, err := upscaylImage(Input{
		ImagePath: inputPath, OutputPath: outputPath, GPUId: &gpu,
		Scale: "3", Compression: "25", UseCustomWidth: true,
		CustomWidth: 800, TileSize: &tile, TTAMode: true,
	})
	if err != nil || got != outputPath {
		t.Fatalf("upscaylImage() = %q, %v", got, err)
	}
	want := []string{"-i", inputPath, "-o", outputPath, "-n", defaultModel,
		"-m", modelsPath, "-f", "png", "-g", "2", "-s", "3",
		"-c", "25", "-w", "800", "-t", "64", "-x"}
	if args := readArgs(t, argsPath); !reflect.DeepEqual(args, want) {
		t.Fatalf("args = %q; want %q", args, want)
	}
}

func TestUpscaylImageMissingModel(t *testing.T) {
	root, argsPath := testResources(t)
	if err := os.Remove(filepath.Join(modelsPath, defaultModel+".param")); err != nil {
		t.Fatal(err)
	}
	_, err := upscaylImage(Input{ImagePath: filepath.Join(root, "image.png")})
	if err == nil || err.Error() != "model does not exist" {
		t.Fatalf("missing model error = %v", err)
	}
	if isFileExist(argsPath) {
		t.Fatal("binary ran with a missing model")
	}
	if isFileExist(filepath.Join(modelsPath, defaultModel+".param")) {
		t.Fatal("model check created the missing file")
	}
}

func TestUpscaylDownloadsRemoteImageAndCleansUp(t *testing.T) {
	root, argsPath := testResources(t)
	mockHTTP(t, func(r *http.Request) (*http.Response, error) {
		return response(http.StatusOK, "image bytes"), nil
	})

	outputPath := filepath.Join(root, "result.png")
	got, err := Upscayl(Input{ImageURL: "https://example.test/image.png?size=large", OutputPath: outputPath})
	if err != nil || got != outputPath {
		t.Fatalf("Upscayl() = %q, %v", got, err)
	}
	args := readArgs(t, argsPath)
	if len(args) < 2 || args[0] != "-i" || args[1] != filepath.Join(root, "input.png") {
		t.Fatalf("input args = %q", args)
	}
	if isFileExist(filepath.Join(root, "input.png")) {
		t.Fatal("temporary downloaded image was not removed")
	}
}

func TestResetRemovesResources(t *testing.T) {
	root, _ := testResources(t)
	if err := Reset(); err != nil {
		t.Fatal(err)
	}
	if isFileExist(root) {
		t.Fatal("resources still exist after reset")
	}
}
