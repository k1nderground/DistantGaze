package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/gofrs/flock"
	"github.com/k1nderground/DistantGaze/core/internal/identity"
)

func Root() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return "", err
	}
	root := filepath.Dir(exe)
	if runtime.GOOS == "darwin" && filepath.Base(root) == "MacOS" {
		root = filepath.Clean(filepath.Join(root, "../../.."))
	}
	if runtime.GOOS == "darwin" && filepath.Base(exe) == "DistantGazeCore" && filepath.Base(root) == "app" {
		root = filepath.Dir(root)
	}
	return root, nil
}
func systemDir() (string, error) {
	var dir string
	switch runtime.GOOS {
	case "windows":
		dir = os.Getenv("LOCALAPPDATA")
	case "darwin":
		var err error
		dir, err = os.UserConfigDir()
		if err != nil {
			return "", err
		}
	default:
		dir = os.Getenv("XDG_DATA_HOME")
		if !filepath.IsAbs(dir) {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			dir = filepath.Join(home, ".local", "share")
		}
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("data path")
	}
	return filepath.Join(dir, "DistantGaze"), nil
}
func private(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !ownerOnly(dir, info) {
		return "", errors.New("private directory required")
	}
	return filepath.EvalSymlinks(dir)
}
func Storage(root, mode string) (string, string, error) {
	app := filepath.Join(root, "app")
	config := filepath.Join(app, "storage")
	if mode == "" {
		raw, err := os.ReadFile(config)
		if err == nil {
			mode = string(raw)
		} else if !os.IsNotExist(err) {
			return "", "", err
		} else {
			mode = "system"
			if ask("Use portable storage in app/data? No selects system storage.\nХранить данные в app/data? Нет — системная папка.") {
				mode = "portable"
			}
			if err = os.MkdirAll(app, 0755); err == nil {
				err = os.WriteFile(config, []byte(mode), 0600)
			}
			if err != nil {
				if !ask("Read-only folder. Use system storage?\nПапка недоступна для записи. Использовать системную?") {
					return "", "", err
				}
				mode = "system"
			}
		}
	}
	var dir string
	var err error
	switch mode {
	case "system":
		dir, err = systemDir()
	case "portable":
		dir = filepath.Join(app, "data")
	default:
		return "", "", errors.New("storage mode")
	}
	if err != nil {
		return "", "", err
	}
	dir, err = private(dir)
	return dir, mode, err
}

// A secondary process can only request a local window. The owner opens it
// directly, so no ticket or port ever enters the mailbox.
func Acquire(dir string) (*flock.Flock, error) {
	mailbox, err := private(filepath.Join(dir, "instance"))
	if err != nil {
		return nil, err
	}
	dir = mailbox
	lock := flock.New(filepath.Join(dir, "core.lock"))
	ok, err := lock.TryLock()
	if err != nil || ok {
		return lock, err
	}
	name := filepath.Join(dir, "open-"+identity.ID())
	if err = os.WriteFile(name, nil, 0600); err != nil {
		return nil, err
	}
	defer os.Remove(name)
	end := time.Now().Add(15 * time.Second)
	for time.Now().Before(end) {
		if _, err = os.Stat(name); os.IsNotExist(err) {
			return nil, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil, errors.New("core timeout")
}
func Requested(dir string) bool {
	dir = filepath.Join(dir, "instance")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	open := false
	for _, e := range entries {
		if len(e.Name()) != 41 || e.Name()[:5] != "open-" || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil || info.Size() != 0 {
			continue
		}
		if os.Remove(filepath.Join(dir, e.Name())) == nil && time.Since(info.ModTime()) < 15*time.Second {
			open = true
		}
	}
	return open
}
func Browser(ctx context.Context, url string) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	switch runtime.GOOS {
	case "windows":
		return exec.CommandContext(ctx, "rundll32.exe", "url.dll,FileProtocolHandler", url).Run()
	case "darwin":
		return exec.CommandContext(ctx, "/usr/bin/open", url).Run()
	default:
		return exec.CommandContext(ctx, "xdg-open", url).Run()
	}
}
func ask(message string) bool {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("/usr/bin/osascript", "-e", `on run argv
display dialog (item 1 of argv) with title "DistantGaze" buttons {"No / Нет","Yes / Да"} default button 1 cancel button 1
end run`, message).Run() == nil
	case "windows":
		cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", `Add-Type -AssemblyName System.Windows.Forms; if ([Windows.Forms.MessageBox]::Show($env:DG_PROMPT,'DistantGaze','YesNo','Question','Button2') -ne 'Yes') {exit 1}`)
		cmd.Env = append(os.Environ(), "DG_PROMPT="+message)
		return cmd.Run() == nil
	default:
		if _, err := exec.LookPath("zenity"); err == nil {
			return exec.Command("zenity", "--question", "--no-markup", "--default-cancel", "--title=DistantGaze", "--text="+message).Run() == nil
		}
		if _, err := exec.LookPath("kdialog"); err == nil {
			return exec.Command("kdialog", "--yesno", message, "--defaultno").Run() == nil
		}
		fmt.Fprintln(os.Stderr, message, "[y/N]")
		var answer string
		fmt.Scanln(&answer)
		return answer == "y" || answer == "Y"
	}
}
func Retry() bool {
	return ask("Cannot open DistantGaze. Check folder permissions and default browser. Retry?\nНе удалось открыть DistantGaze. Проверьте права на папку и браузер по умолчанию. Повторить?")
}

func AcquireExclusive(dir string) (*flock.Flock, error) {
	mailbox, e := private(filepath.Join(dir, "instance"))
	if e != nil {
		return nil, e
	}
	lock := flock.New(filepath.Join(mailbox, "core.lock"))
	ok, e := lock.TryLock()
	if e != nil {
		return nil, e
	}
	if !ok {
		return nil, errors.New("stop Core before migration")
	}
	return lock, nil
}
func ConfirmMigration(mode string) bool {
	return ask("Move settings and profiles to " + mode + "? Original retained. Re-enter secrets.\nПеренести настройки и профили в " + mode + "? Исходная база сохранится. Секреты потребуется ввести заново.")
}
