package filetransfer

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/m1k1o/neko/server/pkg/auth"
	"github.com/m1k1o/neko/server/pkg/types"
	"github.com/m1k1o/neko/server/pkg/utils"

	"github.com/fsnotify/fsnotify"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

const (
	multipartFormMaxMemory = 32 << 20
	maxUploadBodyBytes     = 512 << 20 // 512 MiB
)

func sanitizeFilename(raw string) (string, error) {
	if raw == "" || strings.ContainsAny(raw, "/\\\x00") {
		return "", errors.New("bad filename")
	}
	clean := filepath.Base(filepath.Clean(raw))
	if clean == "" || clean == "." || clean == ".." {
		return "", errors.New("bad filename")
	}
	return clean, nil
}

func NewManager(
	sessions types.SessionManager,
	config *Config,
) *Manager {
	logger := log.With().Str("module", "filetransfer").Logger()

	return &Manager{
		logger:   logger,
		config:   config,
		sessions: sessions,
		shutdown: make(chan struct{}),
	}
}

type Manager struct {
	logger   zerolog.Logger
	config   *Config
	sessions types.SessionManager
	shutdown chan struct{}
	mu       sync.RWMutex
	fileList []Item
}

func (m *Manager) isEnabledForSession(session types.Session) (bool, error) {
	settings := Settings{
		Enabled: true, // defaults to true
	}
	err := m.sessions.Settings().Plugins.Unmarshal(PluginName, &settings)
	if err != nil && !errors.Is(err, types.ErrPluginSettingsNotFound) {
		return false, fmt.Errorf("unable to unmarshal %s plugin settings from global settings: %w", PluginName, err)
	}

	profile := Settings{
		Enabled: true, // defaults to true
	}

	err = session.Profile().Plugins.Unmarshal(PluginName, &profile)
	if err != nil && !errors.Is(err, types.ErrPluginSettingsNotFound) {
		return false, fmt.Errorf("unable to unmarshal %s plugin settings from profile: %w", PluginName, err)
	}

	return m.config.Enabled && (settings.Enabled || session.Profile().IsAdmin) && profile.Enabled, nil
}

func (m *Manager) refresh() (error, bool) {
	// if file transfer is disabled, return immediately without refreshing
	if !m.config.Enabled {
		return nil, false
	}

	files, err := ListFiles(m.config.RootDir)
	if err != nil {
		return err, false
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	// check if file list has changed (todo: use hash instead of comparing all fields)
	changed := false
	if len(files) == len(m.fileList) {
		for i, file := range files {
			if file.Name != m.fileList[i].Name || file.Size != m.fileList[i].Size {
				changed = true
				break
			}
		}
	} else {
		changed = true
	}

	m.fileList = files
	return nil, changed
}

func (m *Manager) broadcastUpdate() {
	for _, session := range m.sessions.List() {
		if !session.State().IsConnected {
			continue
		}
		m.sendUpdate(session)
	}
}

func (m *Manager) sendUpdate(session types.Session) {
	enabled, err := m.isEnabledForSession(session)
	if err != nil || !enabled {
		session.Send(FILETRANSFER_UPDATE, Message{
			Enabled: false,
		})
		return
	}

	m.mu.RLock()
	fileList := m.fileList
	m.mu.RUnlock()

	session.Send(FILETRANSFER_UPDATE, Message{
		Enabled:      m.config.Enabled,
		RootDir:      m.config.RootDir,
		UserDownload: m.config.UserDownload,
		UserUpload:   m.config.UserUpload,
		UserDelete:   m.config.UserDelete,
		Files:        fileList,
	})
}

func (m *Manager) Start() error {
	// send init message once a user connects
	m.sessions.OnConnected(func(session types.Session) {
		m.sendUpdate(session)
	})

	// if file transfer is disabled, return immediately without starting the watcher
	if !m.config.Enabled {
		return nil
	}

	if _, err := os.Stat(m.config.RootDir); os.IsNotExist(err) {
		err = os.Mkdir(m.config.RootDir, os.ModePerm)
		m.logger.Err(err).Msg("creating file transfer directory")
	}

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("unable to start file transfer dir watcher: %w", err)
	}

	if err := watcher.Add(m.config.RootDir); err != nil {
		_ = watcher.Close()
		return fmt.Errorf("unable to watch file transfer dir: %w", err)
	}

	// initial refresh
	err, changed := m.refresh()
	if err != nil {
		_ = watcher.Close()
		return fmt.Errorf("unable to refresh file transfer list: %w", err)
	}
	if changed {
		m.broadcastUpdate()
	}

	go func() {
		defer watcher.Close()

		// periodically refresh file list
		ticker := time.NewTicker(m.config.RefreshInterval)
		defer ticker.Stop()

		for {
			select {
			case <-m.shutdown:
				m.logger.Info().Msg("shutting down file transfer manager")
				return
			case <-ticker.C:
				err, changed := m.refresh()
				if err != nil {
					m.logger.Err(err).Msg("unable to refresh file transfer list")
				}
				if changed {
					m.broadcastUpdate()
				}
			case e, ok := <-watcher.Events:
				if !ok {
					m.logger.Info().Msg("file transfer dir watcher closed")
					return
				}

				if e.Has(fsnotify.Create) || e.Has(fsnotify.Remove) || e.Has(fsnotify.Rename) {
					m.logger.Debug().Str("event", e.String()).Msg("file transfer dir watcher event")

					err, changed := m.refresh()
					if err != nil {
						m.logger.Err(err).Msg("unable to refresh file transfer list")
					}

					if changed {
						m.broadcastUpdate()
					}
				}
			case err := <-watcher.Errors:
				m.logger.Err(err).Msg("error in file transfer dir watcher")
			}
		}
	}()

	return nil
}

func (m *Manager) deleteFileHandler(w http.ResponseWriter, r *http.Request) error {
	session, ok := auth.GetSession(r)
	if !ok {
		return utils.HttpUnauthorized("session not found")
	}

	enabled, err := m.isEnabledForSession(session)
	if err != nil {
		return utils.HttpInternalServerError().
			WithInternalErr(err).
			Msg("error checking file transfer permissions")
	}

	if !enabled {
		return utils.HttpForbidden("file transfer is disabled")
	}

	if !session.Profile().IsAdmin && !m.config.UserDelete {
		return utils.HttpForbidden("file delete is not allowed for non-admin users")
	}

	filename, err := sanitizeFilename(r.URL.Query().Get("filename"))
	if err != nil {
		return utils.HttpBadRequest().
			WithInternalErr(err).
			Msg("bad filename")
	}

	root, err := os.OpenRoot(m.config.RootDir)
	if err != nil {
		return utils.HttpInternalServerError().
			WithInternalErr(err).
			Msg("error accessing file transfer directory")
	}
	defer root.Close()

	if err := root.Remove(filename); err != nil {
		if os.IsNotExist(err) {
			return utils.HttpNotFound("file not found")
		}
		return utils.HttpInternalServerError().
			WithInternalErr(err).
			Msg("error deleting file")
	}

	err, changed := m.refresh()
	if err != nil {
		m.logger.Err(err).Msg("unable to refresh file list after delete")
	}
	if changed {
		m.broadcastUpdate()
	}

	return nil
}

func (m *Manager) Shutdown() error {
	close(m.shutdown)
	return nil
}

func (m *Manager) Route(r types.Router) {
	r.Get("/", m.downloadFileHandler)
	r.Post("/", m.uploadFileHandler)
	r.Delete("/", m.deleteFileHandler)
}

func (m *Manager) WebSocketHandler(session types.Session, msg types.WebSocketMessage) bool {
	switch msg.Event {
	case FILETRANSFER_UPDATE:
		enabled, err := m.isEnabledForSession(session)
		if err != nil || !enabled {
			return true
		}

		err, changed := m.refresh()
		if err != nil {
			m.logger.Err(err).Msg("unable to refresh file transfer list")
		}

		if changed {
			// broadcast update message to all clients
			m.broadcastUpdate()
		} else {
			// send update message to this client only
			m.sendUpdate(session)
		}
		return true
	}

	// not handled by this plugin
	return false
}

func (m *Manager) downloadFileHandler(w http.ResponseWriter, r *http.Request) error {
	session, ok := auth.GetSession(r)
	if !ok {
		return utils.HttpUnauthorized("session not found")
	}

	enabled, err := m.isEnabledForSession(session)
	if err != nil {
		return utils.HttpInternalServerError().
			WithInternalErr(err).
			Msg("error checking file transfer permissions")
	}

	if !enabled {
		return utils.HttpForbidden("file transfer is disabled")
	}

	if !session.Profile().IsAdmin && !m.config.UserDownload {
		return utils.HttpForbidden("file download is not allowed for non-admin users")
	}

	filename, err := sanitizeFilename(r.URL.Query().Get("filename"))
	if err != nil {
		return utils.HttpBadRequest().
			WithInternalErr(err).
			Msg("bad filename")
	}

	root, err := os.OpenRoot(m.config.RootDir)
	if err != nil {
		return utils.HttpInternalServerError().
			WithInternalErr(err).
			Msg("error accessing file transfer directory")
	}
	defer root.Close()

	f, err := root.Open(filename)
	if err != nil {
		if os.IsNotExist(err) {
			return utils.HttpNotFound("file not found")
		}
		return utils.HttpBadRequest().
			WithInternalErr(err).
			Msg("unable to open file")
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return utils.HttpBadRequest("cannot download directory")
	}

	http.ServeContent(w, r, filename, info.ModTime(), f)
	return nil
}

func (m *Manager) uploadFileHandler(w http.ResponseWriter, r *http.Request) error {
	session, ok := auth.GetSession(r)
	if !ok {
		return utils.HttpUnauthorized("session not found")
	}

	enabled, err := m.isEnabledForSession(session)
	if err != nil {
		return utils.HttpInternalServerError().
			WithInternalErr(err).
			Msg("error checking file transfer permissions")
	}

	if !enabled {
		return utils.HttpForbidden("file transfer is disabled")
	}

	if !session.Profile().IsAdmin && !m.config.UserUpload {
		return utils.HttpForbidden("file upload is not allowed for non-admin users")
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBodyBytes)

	err = r.ParseMultipartForm(multipartFormMaxMemory)
	if err != nil || r.MultipartForm == nil {
		return utils.HttpBadRequest().
			WithInternalErr(err).
			Msg("error parsing form")
	}

	defer func() {
		err = r.MultipartForm.RemoveAll()
		if err != nil {
			m.logger.Warn().Err(err).Msg("failed to clean up multipart form")
		}
	}()

	root, err := os.OpenRoot(m.config.RootDir)
	if err != nil {
		return utils.HttpInternalServerError().
			WithInternalErr(err).
			Msg("error accessing file transfer directory")
	}
	defer root.Close()

	for _, formheader := range r.MultipartForm.File["files"] {
		filename, err := sanitizeFilename(filepath.Base(formheader.Filename))
		if err != nil {
			return utils.HttpBadRequest().
				WithInternalErr(err).
				Msg("bad filename")
		}

		if err := func() error {
			formfile, err := formheader.Open()
			if err != nil {
				return utils.HttpBadRequest().
					WithInternalErr(err).
					Msg("error opening formdata file")
			}
			defer formfile.Close()

			f, err := root.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
			if err != nil {
				return utils.HttpInternalServerError().
					WithInternalErr(err).
					Msg("error opening file for writing")
			}
			defer f.Close()

			if _, err = io.Copy(f, formfile); err != nil {
				return utils.HttpInternalServerError().
					WithInternalErr(err).
					Msg("error writing file")
			}
			return nil
		}(); err != nil {
			return err
		}
	}

	// the watcher does not report writes, so it misses the final size of uploaded files
	err, changed := m.refresh()
	if err != nil {
		m.logger.Err(err).Msg("unable to refresh file list after upload")
	}
	if changed {
		m.broadcastUpdate()
	}

	return nil
}
