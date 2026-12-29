package publish

import (
	"bytes"
	"io"

	"os"
	"time"

	"github.com/agrison/go-commons-lang/stringUtils"
	"github.com/nudgebee/application-profiler/api"
	"github.com/nudgebee/application-profiler/internal/agent/util/exec"
	"github.com/nudgebee/application-profiler/pkg/util/compressor"
	fileutils "github.com/nudgebee/application-profiler/pkg/util/file"
	"github.com/nudgebee/application-profiler/pkg/util/log"
	"github.com/pkg/errors"
)

// Publisher is the interface that wraps the basic Do method in order to publish the profiling result
type Publisher interface {
	// Do compress the file and publishes the result
	Do(compressorType compressor.Type, file string, eventType api.OutputType) error
	// DoWithNativeGzipAndSplit compress the file with gzip and split the result file in chunks
	DoWithNativeGzipAndSplit(file, chunkSize string, eventType api.OutputType) error
	// DoStreamGzipAndSplit gzips src straight into <file>.gz and splits it into
	// chunks, without the caller first materialising the raw input on disk.
	DoStreamGzipAndSplit(src io.Reader, file, chunkSize string, eventType api.OutputType) error
}

type publisher struct {
}

// NewPublisher returns a new publisher
func NewPublisher() Publisher {
	return &publisher{}
}

var newPublisher = NewPublisher()

// Do compress the file and publishes the result
func (p publisher) Do(compressorType compressor.Type, filePath string, eventType api.OutputType) error {
	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	var compressedFile *os.File
	resultFile := filePath + compressor.GetExtensionFileByCompressor[compressorType]
	if compressorType != compressor.None {
		compressedFile, err = os.Create(resultFile)
	} else {
		// if no compressor is specified, we just use the original file as the result file
		compressedFile, err = os.Open(resultFile)
		if err != nil {
			return errors.Wrapf(err, "could not open file %s", resultFile)
		}
	}
	if err != nil {
		return errors.Wrapf(err, "could not create result file %s", resultFile)
	}

	comp, err := compressor.Get(compressorType)
	if err != nil {
		return err
	}

	if compressorType != compressor.None {
		err = comp.Encode(compressedFile, file)
		if err != nil {
			return errors.Wrapf(err, "could not compress file %s", resultFile)
		}
	}

	return log.EventLn(
		api.Result,
		api.ResultData{
			Time:            time.Now(),
			ResultType:      eventType,
			File:            resultFile,
			FileSizeInBytes: fileutils.Size(resultFile),
			Checksum:        fileutils.Checksum(resultFile),
			CompressorType:  string(compressorType),
		},
	)
}

// DoWithNativeGzipAndSplit compress the file with gzip and split the result file in chunks
func (p publisher) DoWithNativeGzipAndSplit(file, chunkSize string, eventType api.OutputType) error {
	if !fileutils.Exists(file) {
		return errors.Errorf("file %s does not exist", file)
	}
	if stringUtils.IsBlank(chunkSize) {
		return errors.Errorf("chunk size is mandatory")
	}

	// compresses the file with gzip
	var out bytes.Buffer
	var stderr bytes.Buffer
	cmd := exec.Command("gzip", "-3", file)
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		return errors.Wrapf(err, "gzip failed on file %s; detail: %s", file, stderr.String())
	}

	// split the result file from gzip command with split command
	cmd = exec.Command("split", "-b", chunkSize, file+".gz", file+".gz.")
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	err = cmd.Run()
	if err != nil {
		return errors.Wrapf(err, "split failed on file %s; detail: %s", file+".gz", stderr.String())
	}

	// get the size of the result file
	fileSizeInBytes := fileutils.Size(file + ".gz")

	// try to remove the result file from gzip command since is not needed anymore
	_ = fileutils.Remove(file + ".gz")

	// get the list of chunks and fill the data structure
	chunkFiles := fileutils.List(file + ".gz.*")
	chunkFilesData := make([]api.ChunkData, 0, len(chunkFiles))
	for _, chunkFile := range chunkFiles {
		chunkFilesData = append(
			chunkFilesData,
			api.ChunkData{
				File:            chunkFile,
				FileSizeInBytes: fileutils.Size(chunkFile),
				Checksum:        fileutils.Checksum(chunkFile),
			})
	}

	return log.EventLn(
		api.Result,
		api.ResultData{
			Time:            time.Now(),
			ResultType:      eventType,
			File:            file + ".gz",
			FileSizeInBytes: fileSizeInBytes,
			CompressorType:  compressor.Gzip,
			Chunks:          chunkFilesData,
		},
	)
}

// DoStreamGzipAndSplit gzips src straight into <file>.gz and splits that into
// chunks. The raw input is never written to the agent's disk, so a huge or
// sparse result the target produced (a heap dump especially) cannot fill the
// node — a sparse/zero file compresses to almost nothing, and nothing
// uncompressed is stored.
func (p publisher) DoStreamGzipAndSplit(src io.Reader, file, chunkSize string, eventType api.OutputType) error {
	if stringUtils.IsBlank(chunkSize) {
		return errors.Errorf("chunk size is mandatory")
	}
	gzFile := file + ".gz"
	out, err := os.Create(gzFile)
	if err != nil {
		return errors.Wrapf(err, "could not create %s", gzFile)
	}
	var stderr bytes.Buffer
	cmd := exec.Command("gzip", "-3", "-c")
	cmd.Stdin = src
	cmd.Stdout = out
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	if closeErr := out.Close(); runErr == nil {
		runErr = closeErr
	}
	if runErr != nil {
		_ = fileutils.Remove(gzFile)
		return errors.Wrapf(runErr, "gzip failed while streaming %s; detail: %s", gzFile, stderr.String())
	}

	// split the gzipped stream into chunks
	var out2, stderr2 bytes.Buffer
	cmd = exec.Command("split", "-b", chunkSize, gzFile, gzFile+".")
	cmd.Stdout = &out2
	cmd.Stderr = &stderr2
	if err := cmd.Run(); err != nil {
		return errors.Wrapf(err, "split failed on file %s; detail: %s", gzFile, stderr2.String())
	}

	fileSizeInBytes := fileutils.Size(gzFile)
	_ = fileutils.Remove(gzFile)

	chunkFiles := fileutils.List(gzFile + ".*")
	chunkFilesData := make([]api.ChunkData, 0, len(chunkFiles))
	for _, chunkFile := range chunkFiles {
		chunkFilesData = append(
			chunkFilesData,
			api.ChunkData{
				File:            chunkFile,
				FileSizeInBytes: fileutils.Size(chunkFile),
				Checksum:        fileutils.Checksum(chunkFile),
			})
	}

	return log.EventLn(
		api.Result,
		api.ResultData{
			Time:            time.Now(),
			ResultType:      eventType,
			File:            gzFile,
			FileSizeInBytes: fileSizeInBytes,
			CompressorType:  compressor.Gzip,
			Chunks:          chunkFilesData,
		},
	)
}

// Do compress the file and publishes the result
func Do(compressorType compressor.Type, file string, eventType api.OutputType) error {
	return newPublisher.Do(compressorType, file, eventType)
}

// DoWithNativeGzipAndSplit compress the file with gzip and split the result file in chunks
func DoWithNativeGzipAndSplit(file, chunkSize string, eventType api.OutputType) error {
	return newPublisher.DoWithNativeGzipAndSplit(file, chunkSize, eventType)
}

// DoStreamGzipAndSplit gzips src into <file>.gz and splits it into chunks
func DoStreamGzipAndSplit(src io.Reader, file, chunkSize string, eventType api.OutputType) error {
	return newPublisher.DoStreamGzipAndSplit(src, file, chunkSize, eventType)
}
