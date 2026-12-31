package viberlocal

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// sendOutcome is the result of one injected message: the matching outgoing
// event row when the database poll found it.
type sendOutcome struct {
	Event row
	Found bool
}

// injector abstracts the window-injection mechanism so tests can replace it.
type injector interface {
	Send(ctx context.Context, cfg Config, chatID, text, attName, attMime string, attData []byte) (sendOutcome, error)
}

var newInjector = func(cfg Config, h helpers) injector {
	return &x11Injector{cfg: cfg, h: h}
}

type x11Injector struct {
	cfg Config
	h   helpers
}

// Send performs the clipboard + paste + Return sequence into the running
// Viber window and then polls a fresh database copy for the new outgoing event.
func (x *x11Injector) Send(ctx context.Context, cfg Config, chatID, text, attName, attMime string, attData []byte) (sendOutcome, error) {
	x.cfg = cfg
	if h := resolveHelpers(cfg); h.Xclipset != "" && h.Xsend != "" {
		x.h = h
	}
	if err := cfg.Validate(); err != nil {
		return sendOutcome{}, err
	}
	if x.h.Xsend == "" {
		return sendOutcome{}, fmt.Errorf("viber xsend helper not found")
	}
	if x.h.Xclipset == "" {
		return sendOutcome{}, fmt.Errorf("viber xclipset helper not found")
	}
	win, err := x.window(ctx)
	if err != nil {
		return sendOutcome{}, err
	}
	prev, _ := x.maxEventID(ctx)
	var last sendOutcome
	if len(attData) > 0 {
		out, err := x.sendOne(ctx, cfg, win, prev, chatID, "", attName, attData)
		if err != nil {
			return sendOutcome{}, err
		}
		if out.Found {
			prev = atoi64(out.Event.str("EventID"))
		}
		last = out
	}
	if strings.TrimSpace(text) != "" {
		out, err := x.sendOne(ctx, cfg, win, prev, chatID, text, "", nil)
		if err != nil {
			return sendOutcome{}, err
		}
		last = out
	}
	if !last.Found && strings.TrimSpace(text) == "" && len(attData) == 0 {
		return sendOutcome{}, fmt.Errorf("text or attachment required")
	}
	return last, nil
}

func (x *x11Injector) sendOne(ctx context.Context, cfg Config, win string, prev int64, chatID, text, attName string, attData []byte) (sendOutcome, error) {
	if err := x.activate(ctx, win); err != nil {
		return sendOutcome{}, err
	}
	image := len(attData) > 0
	if image {
		if err := x.setClipboardImage(ctx, attData); err != nil {
			return sendOutcome{}, err
		}
	} else {
		if err := x.setClipboardText(ctx, text); err != nil {
			return sendOutcome{}, err
		}
	}
	if err := x.run(ctx, x.h.Xsend, win, "click", strconv.Itoa(cfg.InputX), strconv.Itoa(cfg.InputY)); err != nil {
		return sendOutcome{}, err
	}
	x.sleep(400 * time.Millisecond)
	if err := x.run(ctx, x.h.Xsend, win, "ctrlv2"); err != nil {
		return sendOutcome{}, err
	}
	if image {
		x.sleep(1500 * time.Millisecond)
	} else {
		x.sleep(900 * time.Millisecond)
	}
	if err := x.run(ctx, x.h.Xsend, win, "key", "Return"); err != nil {
		return sendOutcome{}, err
	}
	delay := time.Duration(cfg.SendDelayMs) * time.Millisecond
	if delay > 0 {
		x.sleep(delay)
	}
	return x.pollOutgoing(ctx, cfg, prev, chatID)
}

func (x *x11Injector) window(ctx context.Context) (string, error) {
	if x.cfg.WindowID != "" {
		return x.cfg.WindowID, nil
	}
	_, sel := discoverWindows(ctx, x.cfg.Display)
	if sel == "" {
		return "", fmt.Errorf("viber window not found")
	}
	return sel, nil
}

func (x *x11Injector) activate(ctx context.Context, win string) error {
	xdotool := x.h.Xdotool
	if xdotool == "" {
		if p, err := exec.LookPath("xdotool"); err == nil {
			xdotool = p
		}
	}
	if xdotool != "" {
		cmd := exec.CommandContext(ctx, xdotool, "windowactivate", "--sync", win)
		cmd.Env = withDisplay(os.Environ(), x.cfg.Display)
		cmd.Stdout, cmd.Stderr = nil, nil
		if err := cmd.Run(); err == nil {
			x.sleep(300 * time.Millisecond)
			return nil
		}
		// Focus fallback; failures are non-fatal because XWayland windows may
		// already be focused.
		fcmd := exec.CommandContext(ctx, xdotool, "windowfocus", "--sync", win)
		fcmd.Env = withDisplay(os.Environ(), x.cfg.Display)
		fcmd.Stdout, fcmd.Stderr = nil, nil
		_ = fcmd.Run()
	}
	x.sleep(300 * time.Millisecond)
	return nil
}

func (x *x11Injector) run(ctx context.Context, path string, args ...string) error {
	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(rctx, path, args...)
	cmd.Env = withDisplay(os.Environ(), x.cfg.Display)
	cmd.Stdout, cmd.Stderr = nil, nil
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("helper %s failed: %v", pathBase(path), err)
	}
	return nil
}

func pathBase(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

func (x *x11Injector) setClipboardText(ctx context.Context, text string) error {
	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(rctx, x.h.Xclipset, "text")
	cmd.Env = withDisplay(os.Environ(), x.cfg.Display)
	cmd.Stdin = strings.NewReader(text)
	cmd.Stdout, cmd.Stderr = nil, nil
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("clipboard text failed: %v", err)
	}
	x.sleep(150 * time.Millisecond)
	return nil
}

func (x *x11Injector) setClipboardImage(ctx context.Context, data []byte) error {
	f, err := os.CreateTemp("", "omnigate-viber-img-*.png")
	if err != nil {
		return err
	}
	name := f.Name()
	if err := os.Chmod(name, 0o600); err != nil {
		f.Close()
		os.Remove(name)
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(name)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(name)
		return err
	}
	defer os.Remove(name)
	return x.run(ctx, x.h.Xclipset, "image/png", name)
}

func (x *x11Injector) sleep(d time.Duration) {
	if d > 0 {
		time.Sleep(d)
	}
}

func (x *x11Injector) maxEventID(ctx context.Context) (int64, error) {
	rows, err := runQuery(ctx, x.cfg, "SELECT COALESCE(MAX(EventID),0) AS m FROM Events", 1)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	return atoi64(rows[0].str("m")), nil
}

// pollOutgoing waits for a new outgoing event in the copied database. If the
// new event landed in another chat (because another conversation was open in
// the UI), it returns an error naming the mismatch.
func (x *x11Injector) pollOutgoing(ctx context.Context, cfg Config, prev int64, chatID string) (sendOutcome, error) {
	sql := fmt.Sprintf("SELECT EventID, ChatID, COALESCE(ContactID,'') AS ContactID, Direction, COALESCE(MessageType,1) AS MessageType, COALESCE(Body,'') AS Body, TimeStamp, COALESCE(PayloadPath,'') AS PayloadPath, COALESCE(Info,'') AS Info, '' AS SenderName FROM Events WHERE EventID > %d AND Direction = 1 ORDER BY EventID DESC LIMIT 5", prev)
	for attempt := 0; attempt < 15; attempt++ {
		rows, err := runQuery(ctx, cfg, sql, 5)
		if err == nil && len(rows) > 0 {
			r := rows[0]
			gotChat := r.str("ChatID")
			if chatID != "" && gotChat != "" && gotChat != chatID {
				return sendOutcome{Event: r, Found: true}, fmt.Errorf("message was injected into open chat %s instead of requested chat %s", gotChat, chatID)
			}
			return sendOutcome{Event: r, Found: true}, nil
		}
		select {
		case <-ctx.Done():
			return sendOutcome{}, ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
	return sendOutcome{}, fmt.Errorf("sent message not found in viber database")
}
