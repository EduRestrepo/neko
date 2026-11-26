package utils

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func Zip(source, zipPath string) error {
	archiveFile, err := os.Create(zipPath)
	if err != nil {
		return err
	}
	defer archiveFile.Close()

	archive := zip.NewWriter(archiveFile)
	defer archive.Close()

	return filepath.Walk(source, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		if !info.IsDir() && !info.Mode().IsRegular() {
			return nil
		}

		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}

		header.Name = strings.TrimPrefix(path, source)

		if info.IsDir() {
			header.Name += "/"
		} else {
			header.Method = zip.Deflate
		}

		writer, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}

		if info.IsDir() {
			return nil
		}

		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()

		_, err = io.Copy(writer, file)
		return err
	})
}

const maxUnzipFileBytes = 512 << 20 // 512 MiB per file

func Unzip(zipPath, target string) error {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer reader.Close()

	cleanTarget, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cleanTarget, 0755); err != nil {
		return err
	}

	targetPrefix := cleanTarget + string(os.PathSeparator)

	for _, file := range reader.File {
		destPath := filepath.Clean(filepath.Join(cleanTarget, file.Name))
		if destPath != cleanTarget && !strings.HasPrefix(destPath, targetPrefix) {
			return fmt.Errorf("illegal file path in zip archive: %s", file.Name)
		}

		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(destPath, file.Mode()); err != nil {
				return err
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
			return err
		}

		fileReader, err := file.Open()
		if err != nil {
			return err
		}

		targetFile, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, file.Mode())
		if err != nil {
			fileReader.Close()
			return err
		}

		n, copyErr := io.Copy(targetFile, io.LimitReader(fileReader, maxUnzipFileBytes+1))
		closeSrcErr := fileReader.Close()
		closeDstErr := targetFile.Close()
		if copyErr != nil {
			return copyErr
		}
		if n > maxUnzipFileBytes {
			return fmt.Errorf("zip entry %s exceeds maximum allowed size", file.Name)
		}
		if closeSrcErr != nil {
			return closeSrcErr
		}
		if closeDstErr != nil {
			return closeDstErr
		}
	}

	return nil
}
