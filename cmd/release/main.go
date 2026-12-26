// Команда release собирает всё, что раздаётся пользователям: установщики и
// архивы для запуска без установки.
//
//	go run ./cmd/release -version 1.0.0
//
// Архивам и пакетам Linux хватает Go. Для остального нужны программы:
// makensis — для установщика Windows, codesign и pkgbuild (есть на каждом
// Mac) — для подписи и установщика macOS. Чего нет, то пропускается; с ключом
// -full сборка в таком случае прерывается.
//
// Для macOS собирается одно приложение на оба вида процессоров, для Windows —
// две программы: с окном и для командной строки. Версии в именах файлов нет,
// чтобы ссылка на последний выпуск никогда не менялась.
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
	version := flag.String("version", "1.0.0", "версия программы, можно с буквой v впереди")
	out := flag.String("out", "dist", "куда сложить файлы")
	only := flag.String("only", "", "собрать не всё: macos или other")
	full := flag.Bool("full", false, "прерваться, если какой-то установщик собрать нечем")
	flag.Parse()
	*version = strings.TrimPrefix(*version, "v")
	check(os.MkdirAll(*out, 0o755))
	tmp, err := os.MkdirTemp("", "kuznya-release-")
	check(err)
	defer os.RemoveAll(tmp)
	if v := []byte(`"ProductVersion": "` + *version + `"`); !bytes.Contains(read("packaging/windows/winres.json"), v) {
		log.Fatalf("в packaging/windows/winres.json другая версия, не %s: поправьте её и пересоберите ресурсы", *version)
	}
	b := builder{version: *version, tmp: tmp, out: *out, full: *full}
	if *only != "macos" {
		b.linuxAndWindows()
	}
	if *only != "other" {
		b.macos()
	}
	b.sum()
}

var licenses = file{name: "ЛИЦЕНЗИИ.txt", data: read("web/dist/licenses.txt")}

func (b *builder) linuxAndWindows() {
	for _, arch := range []string{"amd64", "arm64"} {
		linux := b.build("linux", arch, "")
		b.save("linux-"+arch+".tar.gz", []file{
			{"kuznya", linux, true},
			{"install.sh", read("packaging/linux/install.sh"), true},
			{"kuznya.svg", read("web/src/icon.svg"), false},
			{"ЧИТАЙ.txt", read("packaging/linux/ЧИТАЙ.txt"), false},
			licenses,
		})
		b.packages(arch, linux)
		gui, cli := b.build("windows", arch, "-H=windowsgui"), b.build("windows", arch, "")
		b.put("windows/"+arch+"/Kuznya.exe", gui)
		b.put("windows/"+arch+"/kuznya-cli.exe", cli)
		b.save("windows-"+arch+".zip", []file{
			{"Kuznya.exe", gui, true},
			{"kuznya-cli.exe", cli, true},
			{"ЧИТАЙ.txt", crlf(read("packaging/windows/ЧИТАЙ.txt")), false},
			{licenses.name, crlf(licenses.data), false},
		})
	}
	b.setup()
	b.write("install.sh", read("install.sh"))
}

func (b *builder) macos() {
	universal := fat(b.build("darwin", "amd64", ""), b.build("darwin", "arm64", ""))
	plist := strings.NewReplacer("{{версия}}", b.version, "{{macOS}}", minMacOS(universal)).Replace(string(read("packaging/macos/Info.plist")))
	app := b.sign([]file{
		{"Kuznya.app/Contents/Info.plist", []byte(plist), false},
		{"Kuznya.app/Contents/MacOS/kuznya", universal, true},
		{"Kuznya.app/Contents/Resources/kuznya.icns", icns("packaging/icon"), false},
	})
	b.save("macos.zip", append(app, file{"ЧИТАЙ.txt", read("packaging/macos/ЧИТАЙ.txt"), false}, licenses))
	b.pkg(minMacOS(universal))
}

type builder struct {
	version, tmp, out string
	full              bool
}

// put кладёт файл во временную папку, откуда его возьмут сборщики установщиков.
func (b *builder) put(name string, data []byte) string {
	p := filepath.Join(b.tmp, filepath.FromSlash(name))
	check(os.MkdirAll(filepath.Dir(p), 0o755))
	check(os.WriteFile(p, data, 0o755))
	return p
}

// has проверяет, есть ли нужная программа.
func (b *builder) has(tool, what string) bool {
	if _, err := exec.LookPath(tool); err == nil {
		return true
	}
	if b.full {
		log.Fatalf("%s: нет программы %s", what, tool)
	}
	log.Printf("%s: пропущено, нет программы %s", what, tool)
	return false
}

func (b *builder) command(env []string, name string, args ...string) {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), env...)
	if text, err := cmd.CombinedOutput(); err != nil {
		log.Fatalf("%s: %v\n%s", name, err, text)
	}
}

const nfpm = "github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.2"

// packages собирает пакеты .deb и .rpm.
func (b *builder) packages(arch string, program []byte) {
	dir := filepath.Dir(b.put("linux/"+arch+"/kuznya", program))
	env := []string{"KUZNYA_ARCH=" + arch, "KUZNYA_VERSION=" + b.version, "KUZNYA_FILES=" + dir}
	for kind, title := range map[string]string{"deb": arch, "rpm": map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[arch]} {
		p := filepath.Join(dir, "kuznya."+kind)
		b.command(env, "go", "run", nfpm, "package", "-f", "packaging/linux/nfpm.yaml", "-p", kind, "-t", p)
		b.write("kuznya-"+title+"."+kind, read(p))
	}
}

// setup собирает установщик Windows: один на оба вида процессоров.
func (b *builder) setup() {
	if !b.has("makensis", "установщик Windows") {
		return
	}
	b.put("windows/kuznya.ico", ico("packaging/icon"))
	b.put("windows/"+licenses.name, crlf(licenses.data))
	p := filepath.Join(b.tmp, "Kuznya-Setup.exe")
	b.command(nil, "makensis", "-V2", "-WX", "-DVERSION="+b.version, "-DOUT="+p, "-DFILES="+filepath.Join(b.tmp, "windows"), "packaging/windows/setup.nsi")
	b.write("Kuznya-Setup.exe", read(p))
}

// pkg собирает установщик macOS из уже подписанного приложения.
func (b *builder) pkg(minimum string) {
	if !b.has("pkgbuild", "установщик macOS") {
		return
	}
	root, part, whole := filepath.Join(b.tmp, "root"), filepath.Join(b.tmp, "app.pkg"), filepath.Join(b.tmp, "Kuznya.pkg")
	check(os.MkdirAll(filepath.Join(root, "Applications"), 0o755))
	b.command(nil, "ditto", filepath.Join(b.tmp, "macos", "Kuznya.app"), filepath.Join(root, "Applications", "Kuznya.app"))
	b.command(nil, "pkgbuild", "--root", root, "--install-location", "/", "--component-plist", "packaging/macos/component.plist",
		"--scripts", "packaging/macos/scripts", "--identifier", "ru.kuznya.app", "--version", b.version, "--ownership", "recommended", part)
	about := strings.NewReplacer("{{версия}}", b.version, "{{macOS}}", minimum).Replace(string(read("packaging/macos/distribution.xml")))
	b.command(nil, "productbuild", "--distribution", b.put("distribution.xml", []byte(about)), "--package-path", b.tmp, whole)
	b.write("Kuznya.pkg", read(whole))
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
	b.has("codesign", "подпись приложения macOS")
	return app
}

// save пишет архив: zip для Windows и macOS, tar.gz для Linux.
func (b *builder) save(suffix string, files []file) {
	name := "kuznya-" + suffix
	sort.SliceStable(files, func(i, j int) bool { return files[i].name < files[j].name })
	root, now := "", time.Now().Truncate(time.Second)
	if !strings.HasSuffix(suffix, "macos.zip") {
		root = "kuznya"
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
	b.write(name, buf.Bytes())
}

// write складывает готовый файл к остальным.
func (b *builder) write(name string, data []byte) {
	check(os.WriteFile(filepath.Join(b.out, name), data, 0o644))
	log.Printf("%s: %.1f МБ", name, float64(len(data))/1e6)
}

// sum записывает контрольные суммы всего, что лежит в папке: части выпуска
// собираются на разных машинах.
func (b *builder) sum() {
	const list = "SHA256SUMS"
	files, err := os.ReadDir(b.out)
	check(err)
	var text strings.Builder
	for _, f := range files {
		if f.Name() != list && f.Type().IsRegular() {
			fmt.Fprintf(&text, "%x  %s\n", sha256.Sum256(read(filepath.Join(b.out, f.Name()))), f.Name())
		}
	}
	check(os.WriteFile(filepath.Join(b.out, list), []byte(text.String()), 0o644))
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

// ico собирает значок Windows из готовых картинок.
func ico(dir string) []byte {
	sizes := []int{16, 24, 32, 48, 64, 256}
	var head, body bytes.Buffer
	put := func(v any) { check(binary.Write(&head, binary.LittleEndian, v)) }
	put([]uint16{0, 1, uint16(len(sizes))})
	for _, n := range sizes {
		p := read(filepath.Join(dir, fmt.Sprintf("%d.png", n)))
		put([]uint8{uint8(n), uint8(n), 0, 0}) // 256 записывается нулём
		put([]uint16{1, 32})
		put([]uint32{uint32(len(p)), uint32(6 + 16*len(sizes) + body.Len())})
		body.Write(p)
	}
	return append(head.Bytes(), body.Bytes()...)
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
