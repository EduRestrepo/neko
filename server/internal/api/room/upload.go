package room

import (
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/m1k1o/neko/server/pkg/utils"
)

// maximum upload size
const (
	multipartFormMaxMemory = 32 << 20
	maxRoomUploadBodyBytes = 512 << 20 // 512 MiB
)

func saveUploadedFile(dir string, reqFile *multipart.FileHeader) (string, error) {
	cleanName := filepath.Base(filepath.Clean(reqFile.Filename))
	if cleanName == "" || cleanName == "." || cleanName == ".." || strings.ContainsAny(cleanName, "/\\\x00") {
		return "", utils.HttpBadRequest("invalid uploaded filename")
	}

	dstPath := filepath.Join(dir, cleanName)

	srcFile, err := reqFile.Open()
	if err != nil {
		return "", utils.HttpInternalServerError().
			WithInternalErr(err).
			WithInternalMsg("unable to open uploaded file")
	}
	defer srcFile.Close()

	dstFile, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return "", utils.HttpInternalServerError().
			WithInternalErr(err).
			WithInternalMsg("unable to open destination file")
	}
	defer dstFile.Close()

	if _, err = io.Copy(dstFile, srcFile); err != nil {
		return "", utils.HttpInternalServerError().
			WithInternalErr(err).
			WithInternalMsg("unable to copy uploaded file to destination file")
	}

	return dstPath, nil
}

func (h *RoomHandler) uploadDrop(w http.ResponseWriter, r *http.Request) error {
	if !h.desktop.IsUploadDropEnabled() {
		return utils.HttpBadRequest("upload drop is disabled")
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRoomUploadBodyBytes)

	err := r.ParseMultipartForm(multipartFormMaxMemory)
	if err != nil {
		return utils.HttpBadRequest("failed to parse multipart form").WithInternalErr(err)
	}

	//nolint
	defer r.MultipartForm.RemoveAll()

	X, err := strconv.Atoi(r.FormValue("x"))
	if err != nil {
		return utils.HttpBadRequest("no X coordinate received").WithInternalErr(err)
	}

	Y, err := strconv.Atoi(r.FormValue("y"))
	if err != nil {
		return utils.HttpBadRequest("no Y coordinate received").WithInternalErr(err)
	}

	req_files := r.MultipartForm.File["files"]
	if len(req_files) == 0 {
		return utils.HttpBadRequest("no files received")
	}

	dir, err := os.MkdirTemp("", "neko-drop-*")
	if err != nil {
		return utils.HttpInternalServerError().
			WithInternalErr(err).
			WithInternalMsg("unable to create temporary directory")
	}

	files := make([]string, 0, len(req_files))
	for _, req_file := range req_files {
		dstPath, err := saveUploadedFile(dir, req_file)
		if err != nil {
			_ = os.RemoveAll(dir)
			return err
		}
		files = append(files, dstPath)
	}

	if !h.desktop.DropFiles(X, Y, files) {
		_ = os.RemoveAll(dir)
		return utils.HttpInternalServerError().
			WithInternalMsg("unable to drop files")
	}

	return utils.HttpSuccess(w)
}

func (h *RoomHandler) uploadDialogPost(w http.ResponseWriter, r *http.Request) error {
	if !h.desktop.IsFileChooserDialogEnabled() {
		return utils.HttpBadRequest("file chooser dialog is disabled")
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRoomUploadBodyBytes)

	err := r.ParseMultipartForm(multipartFormMaxMemory)
	if err != nil {
		return utils.HttpBadRequest("failed to parse multipart form").WithInternalErr(err)
	}

	//nolint
	defer r.MultipartForm.RemoveAll()

	req_files := r.MultipartForm.File["files"]
	if len(req_files) == 0 {
		return utils.HttpBadRequest("no files received")
	}

	if !h.desktop.IsFileChooserDialogOpened() {
		return utils.HttpUnprocessableEntity("file chooser dialog is not open")
	}

	dir, err := os.MkdirTemp("", "neko-dialog-*")
	if err != nil {
		return utils.HttpInternalServerError().
			WithInternalErr(err).
			WithInternalMsg("unable to create temporary directory")
	}

	for _, req_file := range req_files {
		if _, err := saveUploadedFile(dir, req_file); err != nil {
			_ = os.RemoveAll(dir)
			return err
		}
	}

	if err := h.desktop.HandleFileChooserDialog(dir); err != nil {
		_ = os.RemoveAll(dir)
		return utils.HttpInternalServerError().
			WithInternalErr(err).
			WithInternalMsg("unable to handle file chooser dialog")
	}

	return utils.HttpSuccess(w)
}

func (h *RoomHandler) uploadDialogClose(w http.ResponseWriter, r *http.Request) error {
	if !h.desktop.IsFileChooserDialogEnabled() {
		return utils.HttpBadRequest("file chooser dialog is disabled")
	}

	if !h.desktop.IsFileChooserDialogOpened() {
		return utils.HttpUnprocessableEntity("file chooser dialog is not open")
	}

	h.desktop.CloseFileChooserDialog()

	return utils.HttpSuccess(w)
}
