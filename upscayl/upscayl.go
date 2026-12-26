// Package upscayl provides a lightweight Go-based CLI wrapper to download,
// configure, and run the Upscayl image upscaling tool. It supports downloading
// models and binaries, managing user config directories, and running the
// Upscayl binary with custom parameters for local or remote images.
package upscayl

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	// baseFolderName is the main directory under user's home for storing Upscayl resources.
	baseFolderName = ".upscayl-cli"

	// baseModelPath defines the relative path for storing models.
	baseModelPath = "/resources/models"

	// basebinaryPath is the relative path for storing the Upscayl binary.
	basebinaryPath = "/resources/bin/upscayl-bin"

	// defaultModel is the default model used for image upscaling.
	defaultModel = "upscayl-standard-4x"

	// binaryUrlFmt is the format URL for downloading the binary based on OS.
	binaryUrlFmt = "https://raw.githubusercontent.com/upscayl/upscayl/main/resources/%s/bin/upscayl-bin"

	// modelBinUrlFmt is the format URL for downloading model .bin files.
	modelBinUrlFmt = "https://raw.githubusercontent.com/upscayl/upscayl/main/resources/models/%s.bin"

	// modelParamUrlFmt is the format URL for downloading model .param files.
	modelParamUrlFmt = "https://raw.githubusercontent.com/upscayl/upscayl/main/resources/models/%s.param"
)

var (
	rootDir           string
	modelsPath        string
	binaryPath        string
	defaultOutputPath string

	// osNameMap maps runtime.GOOS to corresponding folder names for binary download.
	osNameMap = map[string]string{
		"darwin": "mac",
		"linux":  "linux",
	}
)

// isFileExist reports whether a file or directory exists without creating it.
func isFileExist(fpath string) bool {
	_, err := os.Stat(fpath)
	return err == nil
}

// download retrieves a file from the given URL and writes it to the specified file path.
// It returns an error if the HTTP request fails or writing to file fails.
func download(url, fpath string) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to download file: %s", resp.Status)
	}
	outFile, err := os.Create(fpath)
	if err != nil {
		return err
	}
	defer outFile.Close()
	_, err = io.Copy(outFile, resp.Body)
	return err
}

// downloadModel downloads both .bin and .param files for a given model name
// if they are not already present locally.
func downloadModel(model string) error {
	binPath := filepath.Join(modelsPath, model+".bin")
	if !isFileExist(binPath) {
		log.Printf("downloading %s bin file\n", model)
		err := download(fmt.Sprintf(modelBinUrlFmt, model), binPath)
		if err != nil {
			return fmt.Errorf("error downloading bin file %s", err.Error())
		}
	}
	paramPath := filepath.Join(modelsPath, model+".param")
	if !isFileExist(paramPath) {
		log.Printf("downloading %s param file\n", model)
		err := download(fmt.Sprintf(modelParamUrlFmt, model), paramPath)
		if err != nil {
			return fmt.Errorf("error downloading param file %s", err.Error())
		}
	}
	return nil
}

// listModels prints the names of all .bin model files in the root directory.
func listModels() error {
	return filepath.Walk(rootDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() && strings.HasSuffix(info.Name(), ".bin") {
			fmt.Println(info.Name())
		}
		return nil
	})
}

// init sets up the paths. Resources are downloaded when upscaling is requested.
func init() {
	usr, err := user.Current()
	if err != nil {
		log.Fatal("Error getting current user:", err)
		return
	}
	rootDir = filepath.Join(usr.HomeDir, baseFolderName)
	modelsPath = filepath.Join(rootDir, baseModelPath)
	binaryPath = filepath.Join(rootDir, basebinaryPath)
	defaultOutputPath = usr.HomeDir
}

func ensureResources() error {
	if err := os.MkdirAll(modelsPath, 0755); err != nil {
		return err
	}
	if err := downloadModel(defaultModel); err != nil {
		return err
	}

	if !isFileExist(binaryPath) {
		if err := os.MkdirAll(filepath.Dir(binaryPath), 0755); err != nil {
			return err
		}
		log.Println("downloading binary file")
		if err := download(fmt.Sprintf(binaryUrlFmt, osNameMap[runtime.GOOS]), binaryPath); err != nil {
			return err
		}
		if err := os.Chmod(binaryPath, 0755); err != nil {
			return err
		}
	}
	return nil
}

// Input holds all parameters required to perform image upscaling with Upscayl.
type Input struct {
	ImagePath      string `json:"imagePath"`      // Path to local image file
	ImageURL       string `json:"imageUrl"`       // URL of the image to upscale
	OutputPath     string `json:"outputPath"`     // Path to save the upscaled image
	ModelPath      string `json:"modelPath"`      // Path to model directory
	Model          string `json:"model"`          // Model name to use (without extension)
	SaveImageAs    string `json:"saveImageAs"`    // Output image format (png, jpg, etc.)
	GPUId          *int   `json:"gpuId"`          // Optional GPU ID to use
	Scale          string `json:"scale"`          // Scale factor (default is "4")
	Overwrite      bool   `json:"overwrite"`      // Whether to overwrite existing file
	Compression    string `json:"compression"`    // Output compression level
	CustomWidth    int    `json:"customWidth"`    // Desired width if UseCustomWidth is true
	UseCustomWidth bool   `json:"useCustomWidth"` // Flag to enable custom width
	TileSize       *int   `json:"tileSize"`       // Optional tile size for upscaling
	TTAMode        bool   `json:"ttaMode"`        // Enable test-time augmentation mode
}

// Upscayl validates and processes the input configuration, downloads remote image
// if needed, and then runs the upscaling process. Returns the path to the output image.
func Upscayl(input Input) (string, error) {
	if input.ImagePath == "" && input.ImageURL == "" {
		return "", errors.New("input path or url not set")
	}
	if input.ImagePath != "" && input.ImageURL != "" {
		return "", errors.New("only 1 of the input allowed")
	}
	var ext string
	if input.ImageURL != "" {
		parsedURL, err := url.Parse(input.ImageURL)
		if err != nil {
			return "", err
		}
		ext = path.Ext(parsedURL.Path)
		if ext != ".png" && ext != ".jpg" && ext != ".jpeg" && ext != ".webp" {
			return "", errors.New("invalid extension in url expected .png, .jpg, .jpeg, .webp")
		}
	}
	if err := ensureResources(); err != nil {
		return "", err
	}
	if input.ImageURL != "" {
		tmpFilePath := filepath.Join(rootDir, "input"+ext)
		if err := download(input.ImageURL, tmpFilePath); err != nil {
			return "", err
		}
		defer os.Remove(tmpFilePath)
		input.ImagePath = tmpFilePath
	}
	return upscaylImage(input)
}

// upscaylImage builds the CLI command and executes the Upscayl binary with the provided input.
// Returns the final output path or an error if the command fails.
func upscaylImage(input Input) (string, error) {
	args := make([]string, 0)
	args = append(args, "-i", input.ImagePath)
	if input.OutputPath == "" {
		input.OutputPath = filepath.Join(defaultOutputPath, filepath.Base(input.ImagePath))
	}
	args = append(args, "-o", input.OutputPath)
	if input.Model == "" {
		input.Model = defaultModel
	}
	args = append(args, "-n", input.Model)
	if input.ModelPath == "" {
		input.ModelPath = modelsPath
	}
	if !isFileExist(filepath.Join(input.ModelPath, input.Model+".bin")) || !isFileExist(filepath.Join(input.ModelPath, input.Model+".param")) {
		return "", errors.New("model does not exist")
	}
	args = append(args, "-m", input.ModelPath)
	if input.SaveImageAs == "" {
		input.SaveImageAs = filepath.Ext(input.ImagePath)[1:]
	}
	args = append(args, "-f", input.SaveImageAs)
	if input.GPUId != nil {
		args = append(args, "-g", fmt.Sprint(*input.GPUId))
	}
	if input.Scale == "" {
		input.Scale = "4"
	}
	args = append(args, "-s", input.Scale)
	if input.Compression == "" {
		input.Compression = "0"
	}
	args = append(args, "-c", input.Compression)
	if input.UseCustomWidth {
		args = append(args, "-w", fmt.Sprint(input.CustomWidth))
	}
	if input.TileSize != nil {
		args = append(args, "-t", fmt.Sprint(*input.TileSize))
	}
	if input.TTAMode {
		args = append(args, "-x")
	}
	cmd := exec.Command(binaryPath, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return input.OutputPath, cmd.Run()
}

// Reset deletes the entire root directory along with downloaded models and binary.
func Reset() error {
	return os.RemoveAll(rootDir)
}

// Download manually downloads the specified model's .bin and .param files.
func Download(model string) error {
	if err := os.MkdirAll(modelsPath, 0755); err != nil {
		return err
	}
	return downloadModel(model)
}

// List prints all available model .bin files found in the local directory.
func List() error {
	return listModels()
}
