package desktop

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/m1k1o/neko/server/pkg/types"
	"github.com/m1k1o/neko/server/pkg/xevent"
)

const (
	// MIME type for plain text in clipboard
	clipboardTextPlainTarget = "UTF8_STRING"

	// MIME type for HTML in clipboard
	clipboardTextHtmlTarget = "text/html"

	// timeout for xclip clipboard operations
	clipboardCmdTimeout = 5 * time.Second
)

func (manager *DesktopManagerCtx) ClipboardGetText() (*types.ClipboardText, error) {
	text, err := manager.ClipboardGetBinary(clipboardTextPlainTarget)
	if err != nil {
		return nil, err
	}

	// Rich text must not always be available, can fail silently.
	html, _ := manager.ClipboardGetBinary(clipboardTextHtmlTarget)

	return &types.ClipboardText{
		Text: string(text),
		HTML: string(html),
	}, nil
}

func (manager *DesktopManagerCtx) ClipboardSetText(data types.ClipboardText) error {
	// TODO: Refactor.
	// Current implementation is unable to set multiple targets. HTML
	// is set, if available. Otherwise plain text.

	if data.HTML != "" {
		return manager.ClipboardSetBinary(clipboardTextHtmlTarget, []byte(data.HTML))
	}

	return manager.ClipboardSetBinary(clipboardTextPlainTarget, []byte(data.Text))
}

func (manager *DesktopManagerCtx) ClipboardGetBinary(mime string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), clipboardCmdTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-out", "-target", mime)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return nil, err
		}
		return nil, fmt.Errorf("%s", msg)
	}

	return stdout.Bytes(), nil
}

func (manager *DesktopManagerCtx) replaceClipboardCommand(newCmd *exec.Cmd) {
	// Swap the current clipboard command with the new one.
	oldCmd := manager.clipboardCommand.Swap(newCmd)

	if oldCmd == nil || oldCmd.Process == nil {
		return
	}

	// If there is a previous command running, attempt to kill it.
	if err := oldCmd.Process.Kill(); err != nil {
		manager.logger.Debug().Err(err).Msg("previous clipboard command already finished")
	} else {
		manager.logger.Debug().Msg("killed previous clipboard command")
	}
}

func (manager *DesktopManagerCtx) ClipboardSetBinary(mime string, data []byte) error {
	cmd := exec.Command("xclip", "-selection", "clipboard", "-in", "-target", mime)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}

	// We need to wait until the data came to the clipboard.
	wait := make(chan struct{}, 1)
	xevent.Emmiter.Once("clipboard-updated", func(payload ...any) {
		select {
		case wait <- struct{}{}:
		default:
		}
	})

	err = cmd.Start()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return err
		}
		return fmt.Errorf("%s", msg)
	}

	// Shutdown previous command if it exists and replace it with the started one.
	manager.replaceClipboardCommand(cmd)

	manager.wg.Go(func() {
		if err := cmd.Wait(); err != nil {
			msg := strings.TrimSpace(stderr.String())
			manager.logger.Debug().Err(err).Msgf("clipboard command finished with error: %s", msg)
		} else {
			manager.logger.Debug().Msg("clipboard command finished successfully")
		}
	})

	_, err = stdin.Write(data)
	closeErr := stdin.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}

	select {
	case <-manager.shutdown:
		return fmt.Errorf("clipboard manager is shutting down")
	case <-wait:
	case <-time.After(clipboardCmdTimeout):
		return fmt.Errorf("timed out waiting for clipboard update")
	}

	return nil
}

func (manager *DesktopManagerCtx) ClipboardGetTargets() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), clipboardCmdTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "xclip", "-selection", "clipboard", "-out", "-target", "TARGETS")

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		return nil, fmt.Errorf("%s", msg)
	}

	var response []string
	targets := strings.Split(stdout.String(), "\n")
	for _, target := range targets {
		if target == "" {
			continue
		}

		if !strings.Contains(target, "/") {
			continue
		}

		response = append(response, target)
	}

	return response, nil
}
