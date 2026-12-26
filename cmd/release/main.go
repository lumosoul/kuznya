// Команда release собирает готовые к раздаче архивы для всех систем. Работает
// на любой из них и ничего, кроме Go, не требует. Чтобы приложение для macOS
// получилось подписанным, нужна ещё codesign (есть на каждом Mac) или rcodesign.
//
//	go run ./cmd/release -version 1.0.0
//
// Для macOS собирается одно приложение на оба вида процессоров, для Windows —
// две программы: с окном и для командной строки.
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/macho"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// file — файл внутри архива.
type file struct {
	name string
	data []byte
	exec bool
}

func main() {
	log.SetFlags(0)
	version := flag.String("version", "1.0.0", "версия программы")
	out := flag.String("out", "dist", "куда сложить архивы")
	flag.Parse()
	check(os.MkdirAll(*out, 0o755))
	tmp, err := os.MkdirTemp("", "kuznya-release-")
	check(err)
	defer os.RemoveAll(tmp)
	b := builder{version: *version, tmp: tmp}
	licenses := file{name: "ЛИЦЕНЗИИ.txt", data: read("web/dist/licenses.txt")}

	for _, arch := range []string{"amd64", "arm64"} {
		b.save(*out, "linux-"+arch+".tar.gz", []file{
			{"kuznya", b.build("linux", arch, ""), true},
			{"install.sh", read("packaging/linux/install.sh"), true},
			{"kuznya.svg", read("web/src/icon.svg"), false},
			{"ЧИТАЙ.txt", read("packaging/linux/ЧИТАЙ.txt"), false},
			licenses,
		})
		b.save(*out, "windows-"+arch+".zip", []file{
			{"Kuznya.exe", b.build("windows", arch, "-H=windowsgui"), true},
			{"kuznya-cli.exe", b.build("windows", arch, ""), true},
			{"ЧИТАЙ.txt", crlf(read("packaging/windows/ЧИТАЙ.txt")), false},
			{licenses.name, crlf(licenses.data), false},
		})
	}
	universal := fat(b.build("darwin", "amd64", ""), b.build("darwin", "arm64", ""))
	plist := strings.ReplaceAll(string(read("packaging/macos/Info.plist")), "{{версия}}", *version)
	plist = strings.ReplaceAll(plist, "{{macOS}}", minMacOS(universal))
	b.save(*out, "macos.zip", append(b.sign([]file{
		{"Kuznya.app/Contents/Info.plist", []byte(plist), false},
		{"Kuznya.app/Contents/MacOS/kuznya", universal, true},
		{"Kuznya.app/Contents/Resources/kuznya.icns", icns("packaging/icon"), false},
	}), file{"ЧИТАЙ.txt", read("packaging/macos/ЧИТАЙ.txt"), false}, licenses))
	check(os.WriteFile(filepath.Join(*out, "SHA256SUMS"), []byte(strings.Join(b.sums, "")), 0o644))
}

type builder struct {
	version, tmp string
	sums         []string
}

func (b *builder) build(goos, arch, link string) []byte {
	name := filepath.Join(b.tmp, goos+arch+link)
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", strings.TrimSpace("-s -w -X main.version="+b.version+" "+link), "-o", name, "./cmd/kuznya")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+arch)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		log.Fatalf("сборка %s/%s: %v", goos, arch, err)
	}
	return read(name)
}

// sign подписывает приложение macOS целиком. Подпись безымянная и платной
// подписи разработчика не заменяет, но без неё macOS объявляет скачанное
// приложение повреждённым и не предлагает открыть его всё равно.
func (b *builder) sign(app []file) []file {
	for _, tool := range [][]string{{"codesign", "--force", "--sign", "-"}, {"rcodesign", "sign"}} {
		if _, err := exec.LookPath(tool[0]); err != nil {
			continue
		}
		root := filepath.Join(b.tmp, "macos")
		for _, f := range app {
			p := filepath.Join(root, filepath.FromSlash(f.name))
			check(os.MkdirAll(filepath.Dir(p), 0o755))
			check(os.WriteFile(p, f.data, 0o755))
		}
		cmd := exec.Command(tool[0], append(tool[1:], filepath.Join(root, "Kuznya.app"))...)
		if text, err := cmd.CombinedOutput(); err != nil {
			log.Fatalf("подпись приложения для macOS: %v\n%s", err, text)
		}
		var out []file
		check(filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(root, p)
			out = append(out, file{filepath.ToSlash(rel), read(p), filepath.Base(filepath.Dir(p)) == "MacOS"})
			return err
		}))
		return out
	}
	log.Print("приложение для macOS не подписано: нет ни codesign, ни rcodesign")
	return app
}

// save пишет архив: zip для Windows и macOS, tar.gz для Linux.
func (b *builder) save(dir, suffix string, files []file) {
	name := "kuznya-" + b.version + "-" + suffix
	sort.SliceStable(files, func(i, j int) bool { return files[i].name < files[j].name })
	root, now := "", time.Now().Truncate(time.Second)
	if !strings.HasSuffix(suffix, "macos.zip") {
		root = "kuznya-" + b.version
	}
	var buf bytes.Buffer
	mode := func(f file) os.FileMode {
		if f.exec {
			return 0o755
		}
		return 0o644
	}
	if strings.HasSuffix(name, ".zip") {
		z := zip.NewWriter(&buf)
		for _, f := range files {
			h := &zip.FileHeader{Name: path.Join(root, f.name), Method: zip.Deflate, Modified: now}
			h.SetMode(mode(f))
			w, err := z.CreateHeader(h)
			check(err)
			_, err = w.Write(f.data)
			check(err)
		}
		check(z.Close())
	} else {
		g, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		t := tar.NewWriter(g)
		for _, f := range files {
			check(t.WriteHeader(&tar.Header{Name: path.Join(root, f.name), Mode: int64(mode(f)), Size: int64(len(f.data)), ModTime: now}))
			_, err := t.Write(f.data)
			check(err)
		}
		check(t.Close())
		check(g.Close())
	}
	check(os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644))
	b.sums = append(b.sums, fmt.Sprintf("%x  %s\n", sha256.Sum256(buf.Bytes()), name))
	log.Printf("%s: %.1f МБ", name, float64(buf.Len())/1e6)
}

// fat склеивает программы для разных процессоров в одну: macOS сама выберет
// подходящую часть.
func fat(parts ...[]byte) []byte {
	const align = 14 // 2¹⁴: страница памяти на Apple Silicon
	head := new(bytes.Buffer)
	put := func(v ...uint32) { check(binary.Write(head, binary.BigEndian, v)) }
	put(macho.MagicFat, uint32(len(parts)))
	var body bytes.Buffer
	for _, p := range parts {
		m, err := macho.NewFile(bytes.NewReader(p))
		check(err)
		at := (body.Len() + 1<<align - 1) &^ (1<<align - 1)
		body.Write(make([]byte, at-body.Len()))
		body.Write(p)
		put(uint32(m.Cpu), m.SubCpu, uint32(at+1<<align), uint32(len(p)), align)
	}
	return append(append(head.Bytes(), make([]byte, 1<<align-head.Len())...), body.Bytes()...)
}

// minMacOS читает из программы, с какой версии macOS она работает.
func minMacOS(universal []byte) string {
	const buildVersion = 0x32
	f, err := macho.NewFatFile(bytes.NewReader(universal))
	check(err)
	for _, l := range f.Arches[0].Loads {
		if r := l.Raw(); binary.LittleEndian.Uint32(r) == buildVersion {
			v := binary.LittleEndian.Uint32(r[12:])
			return fmt.Sprintf("%d.%d", v>>16, v>>8&0xff)
		}
	}
	log.Fatal("в программе нет минимальной версии macOS")
	return ""
}

// icns собирает значок macOS из готовых картинок.
func icns(dir string) []byte {
	var body bytes.Buffer
	for _, e := range []struct{ id, png string }{{"ic11", "32"}, {"ic12", "64"}, {"ic07", "128"}, {"ic08", "256"}, {"ic13", "256"}, {"ic09", "512"}, {"ic14", "512"}, {"ic10", "1024"}} {
		p := read(filepath.Join(dir, e.png+".png"))
		body.WriteString(e.id)
		check(binary.Write(&body, binary.BigEndian, uint32(len(p)+8)))
		body.Write(p)
	}
	out := bytes.NewBufferString("icns")
	check(binary.Write(out, binary.BigEndian, uint32(body.Len()+8)))
	_, err := io.Copy(out, &body)
	check(err)
	return out.Bytes()
}

func crlf(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\n"), []byte("\r\n")) }

func read(name string) []byte {
	b, err := os.ReadFile(name)
	check(err)
	return b
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
