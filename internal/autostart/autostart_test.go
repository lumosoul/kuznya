package autostart

import (
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTemporaryCopy(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Skip(err)
	}
	for p, want := range map[string]bool{
		filepath.Join(tmp, "kuznya.zip.1", "Kuznya.exe"):                                       true,
		"/private/var/folders/ab/cd/X/AppTranslocation/1-2/d/Kuznya.app/Contents/MacOS/kuznya": true,
		filepath.Join(filepath.Dir(tmp), "программы", "kuznya"):                                false,
		"/Applications/Kuznya.app/Contents/MacOS/kuznya":                                       false,
		tmp + "-настоящая" + string(filepath.Separator) + "kuznya":                             false,
	} {
		if temporary(p) != want {
			t.Errorf("%s: временная копия %v, ожидалось %v", p, !want, want)
		}
	}
}

func TestDesktopEntry(t *testing.T) {
	e := desktopEntry(`/home/me/мои программы/100%/ку"зня`)
	want := `Exec="/home/me/мои программы/100%%/ку\\"зня" collect`
	if !strings.Contains(e, want+"\n") {
		t.Errorf("нет строки %q в\n%s", want, e)
	}
	for _, l := range strings.Split(strings.TrimSpace(e), "\n")[1:] {
		if !strings.Contains(l, "=") {
			t.Errorf("строка без ключа: %q", l)
		}
	}
}

func TestLaunchAgentIsValidXML(t *testing.T) {
	s := launchAgent("/Users/me/Кузня & Ко/<kuznya>")
	d := xml.NewDecoder(strings.NewReader(s))
	d.Strict = true
	var values []string
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if c, ok := tok.(xml.CharData); ok {
			if v := strings.TrimSpace(string(c)); v != "" {
				values = append(values, v)
			}
		}
	}
	got := strings.Join(values, "|")
	if !strings.Contains(got, "/Users/me/Кузня & Ко/<kuznya>|collect") {
		t.Errorf("аргументы искажены: %s", got)
	}
}
