package bundle

import (
	"bytes"
	"debug/elf"
	"debug/macho"
	"encoding/binary"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/v2-labs/orender-dispatch/internal/openrender"
)

// The ten names of contracts/bundle-format.md, "Standard display types", copied by hand.
var contractBuiltinTypes = []string{"file", "tiff", "png", "shadow", "zfile", "tsm", "openexr", "rgbe", "oiio", "framebuffer"}

// The names that need no driver file.
var contractDriverlessTypes = []string{"file", "tiff", "png", "shadow", "zfile", "tsm"}

func enabledNames(set map[string]bool) []string {
	var out []string
	for key, ok := range set {
		if ok {
			out = append(out, key)
		}
	}
	slices.Sort(out)
	return out
}

// installWithDrivers makes the display directory of an install that holds the named files.
func installWithDrivers(t *testing.T, names ...string) *openrender.Install {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "displays")
	files := map[string]string{}
	for _, name := range names {
		files["displays/"+name] = "driver"
	}
	if len(files) == 0 {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	} else {
		writeTree(t, filepath.Dir(dir), files)
	}
	return &openrender.Install{Home: filepath.Dir(dir), SearchDirs: map[openrender.SearchKind][]string{openrender.SearchDisplay: {dir}}}
}

func TestStandardDisplayTypes(t *testing.T) {
	tests := []struct {
		name    string
		install *openrender.Install
		want    []string
	}{
		{"no install: the ten of the contract", nil, contractBuiltinTypes},
		{"an install whose display directory is empty: only the names that need no driver", installWithDrivers(t), contractDriverlessTypes},
		{"an install with its own driver", installWithDrivers(t, "mydriver.dsply"), append(slices.Clone(contractDriverlessTypes), "mydriver")},
		{"an install that ships openexr", installWithDrivers(t, "openexr.dsply", "framebuffer.dsply"), append(slices.Clone(contractDriverlessTypes), "openexr", "framebuffer")},
		{"only .dsply files are drivers", installWithDrivers(t, "a.dsply", "notes.txt", "b.so", "c.dsply.bak", "d"), append(slices.Clone(contractDriverlessTypes), "a")},
		{"an install with no display directory known", &openrender.Install{}, contractDriverlessTypes},
		{"an install whose display directory does not exist", &openrender.Install{SearchDirs: map[openrender.SearchKind][]string{openrender.SearchDisplay: {filepath.Join(t.TempDir(), "absent")}}}, contractDriverlessTypes},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := enabledNames(StandardDisplayTypes(tc.install))
			want := slices.Clone(tc.want)
			slices.Sort(want)
			if len(want) == 0 || !slices.Equal(got, want) {
				t.Fatalf("standard types = %v, want %v", got, want)
			}
		})
	}
}

func TestStandardDisplayTypesReadsTheDirectoryItIsGiven(t *testing.T) {
	var asked []string
	readDir := func(name string) ([]fs.DirEntry, error) {
		asked = append(asked, name)
		return fstest.MapFS{"x.dsply": {}, "dir.dsply/inner": {}, "y.txt": {}}.ReadDir(".")
	}
	install := &openrender.Install{SearchDirs: map[openrender.SearchKind][]string{openrender.SearchDisplay: {"/d1", "/d2"}}}
	got := enabledNames(standardDisplayTypes(install, readDir))
	if want := []string{"file", "png", "shadow", "tiff", "tsm", "x", "zfile"}; !slices.Equal(got, want) {
		t.Fatalf("standard types = %v, want %v (a directory named like a driver is not one)", got, want)
	}
	if !slices.Equal(asked, []string{"/d1", "/d2"}) {
		t.Fatalf("read %v, want both display directories of the install", asked)
	}
}

func TestDisplayNativeIsExactAndCaseSensitive(t *testing.T) {
	use := func(typ string) DisplayUse {
		return DisplayUse{Type: typ, File: "scene/a.rib", Line: 3, Statement: `Display "output/x.tif" "` + typ + `" "rgba"`}
	}
	standard := []string{"file", "tiff", "png", "shadow", "zfile", "tsm", "openexr", "rgbe", "oiio", "framebuffer"}
	nonStandard := []string{"it", "mydriver", "File", "TIFF", "file ", " file", "custom", "tiff/x", "./file", "/usr/lib/file", "../file", "a/b"}
	var uses []DisplayUse
	for _, typ := range append(slices.Clone(standard), nonStandard...) {
		uses = append(uses, use(typ))
	}
	// Even an install that ships a driver cannot make a name with a slash standard.
	install := installWithDrivers(t, "mydriver.dsply")
	for _, tc := range []struct {
		name    string
		install *openrender.Install
		flagged []string
	}{
		{"no install", nil, nonStandard},
		{"an install that ships mydriver", install, append(slices.DeleteFunc(slices.Clone(nonStandard), func(s string) bool { return s == "mydriver" }), "openexr", "rgbe", "oiio", "framebuffer")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, flag := range DisplayNative(uses, tc.install) {
				if flag.Kind != KindDisplayType || flag.Path != "scene/a.rib" {
					t.Errorf("flag = %+v, want a display-type flag of scene/a.rib", flag)
				}
				typ, ok := DisplayTypeOf(flag)
				if !ok {
					t.Errorf("the type cannot be read back from %+v", flag)
				}
				got = append(got, typ)
			}
			want := slices.Clone(tc.flagged)
			slices.Sort(got)
			slices.Sort(want)
			if len(want) == 0 || !slices.Equal(got, want) {
				t.Fatalf("flagged types = %q, want %q", got, want)
			}
		})
	}
}

func TestATypeWithASlashIsNeverStandard(t *testing.T) {
	set := map[string]bool{"file": true, "a/b": true, "/abs": true, "mydriver": true}
	for typ, want := range map[string]bool{"file": true, "mydriver": true, "File": false, "a/b": false, "/abs": false, "./file": false, "": false} {
		if got := IsStandardDisplayType(set, typ); got != want {
			t.Errorf("IsStandardDisplayType(%q) = %v, want %v", typ, got, want)
		}
	}
}

func TestDisplayTypeOfReadsOnlyDisplayFlags(t *testing.T) {
	good := NativeFlag{Path: "scene/a.rib", Kind: KindDisplayType, Statement: `scene/a.rib:3: Display "output/x.tif" "mydriver" "rgba"`}
	if typ, ok := DisplayTypeOf(good); !ok || typ != "mydriver" {
		t.Errorf("DisplayTypeOf(%+v) = %q, %v", good, typ, ok)
	}
	for name, flag := range map[string]NativeFlag{
		"a file kind":                  {Path: "x.so", Kind: KindLibraryName},
		"no statement":                 {Path: "scene/a.rib", Kind: KindDisplayType},
		"a statement that is no RIB":   {Path: "scene/a.rib", Kind: KindDisplayType, Statement: `scene/a.rib:3: "unterminated`},
		"another request":              {Path: "scene/a.rib", Kind: KindDisplayType, Statement: `scene/a.rib:3: Sphere 1 -1 1 360`},
		"a Display with too few names": {Path: "scene/a.rib", Kind: KindDisplayType, Statement: `scene/a.rib:3: Display "output/x.tif"`},
	} {
		if typ, ok := DisplayTypeOf(flag); ok {
			t.Errorf("%s: DisplayTypeOf = %q, true, want false", name, typ)
		}
	}
}

// elfHeader is the 64-byte header of an empty ELF64 shared object.
func elfHeader() []byte {
	h := make([]byte, 64)
	copy(h, "\x7fELF\x02\x01\x01")
	binary.LittleEndian.PutUint16(h[16:], 3)    // ET_DYN
	binary.LittleEndian.PutUint16(h[18:], 0x3e) // x86-64
	binary.LittleEndian.PutUint32(h[20:], 1)    // EV_CURRENT
	binary.LittleEndian.PutUint16(h[52:], 64)   // the header's size
	binary.LittleEndian.PutUint16(h[54:], 56)   // a program header's size
	binary.LittleEndian.PutUint16(h[58:], 64)   // a section header's size
	return h
}

// machoHeader is the 32-byte header of a Mach-O 64-bit arm64 dylib with no load command.
func machoHeader() []byte {
	h := make([]byte, 32)
	binary.LittleEndian.PutUint32(h[0:], 0xfeedfacf)
	binary.LittleEndian.PutUint32(h[4:], 0x0100000c) // arm64
	binary.LittleEndian.PutUint32(h[12:], 6)         // MH_DYLIB
	return h
}

// fatMachoHeader is a universal binary that holds machoHeader once.
func fatMachoHeader() []byte {
	h := make([]byte, 64+32)
	binary.BigEndian.PutUint32(h[0:], 0xcafebabe)
	binary.BigEndian.PutUint32(h[4:], 1)
	binary.BigEndian.PutUint32(h[8:], 0x0100000c)
	binary.BigEndian.PutUint32(h[16:], 64) // offset
	binary.BigEndian.PutUint32(h[20:], 32) // size
	binary.BigEndian.PutUint32(h[24:], 6)  // align
	copy(h[64:], machoHeader())
	return h
}

// javaClassHeader begins like a universal binary: its magic is 0xcafebabe too.
func javaClassHeader() []byte { return []byte{0xca, 0xfe, 0xba, 0xbe, 0, 0, 0, 0x41, 0, 1} }

func TestTheTestHeadersAreRealBinaries(t *testing.T) {
	// A detection test that feeds headers the debug packages refuse would pass for the wrong reason.
	if _, err := elf.NewFile(bytes.NewReader(elfHeader())); err != nil {
		t.Fatalf("debug/elf refuses the ELF header: %v", err)
	}
	if _, err := macho.NewFile(bytes.NewReader(machoHeader())); err != nil {
		t.Fatalf("debug/macho refuses the Mach-O header: %v", err)
	}
	if fat, err := macho.NewFatFile(bytes.NewReader(fatMachoHeader())); err != nil || len(fat.Arches) != 1 {
		t.Fatalf("debug/macho refuses the universal header: %v", err)
	}
	if _, err := macho.NewFatFile(bytes.NewReader(javaClassHeader())); err == nil {
		t.Fatalf("debug/macho takes a Java class header for a universal binary: the test would prove nothing")
	}
}

func TestNativeFileFlagsByMagicNumberAndName(t *testing.T) {
	files := fstest.MapFS{
		"textures/plain.bin":      {Data: elfHeader()},
		"textures/mach.dat":       {Data: machoHeader()},
		"textures/universal.dat":  {Data: fatMachoHeader()},
		"textures/Thing.class":    {Data: javaClassHeader()},
		"textures/notes.txt":      {Data: []byte("hello")},
		"textures/empty":          {Data: nil},
		"textures/short":          {Data: []byte{0x7f, 'E'}},
		"textures/driver.dsply":   {Data: []byte("text, but named like a driver")},
		"textures/libgen.so":      {Data: []byte("text, but named like a library")},
		"textures/libgen.dylib":   {Data: []byte("text")},
		"textures/LIBGEN.SO":      {Data: []byte("text")},
		"textures/libgen.so.1":    {Data: []byte("text")},
		"textures/libgen.so.1.2":  {Data: []byte("text")},
		"textures/LIBGEN.SO.12":   {Data: []byte("text")},
		"textures/libgen.so.x":    {Data: []byte("text")},
		"textures/libgen.so.1x":   {Data: []byte("text")},
		"textures/libgen.so.1.x":  {Data: []byte("text")},
		"textures/libgen.so.":     {Data: []byte("text")},
		"textures/libgen.so..1":   {Data: []byte("text")},
		"textures/libgen.so1":     {Data: []byte("text")},
		"textures/libgen.so-1":    {Data: []byte("text")},
		"textures/libgen.dylib.1": {Data: []byte("text")},
		"textures/libgen.1.so":    {Data: []byte("text")},
		"textures/dir.so.1/inner": {Data: []byte("a file under a directory called .so.1")},
		"shaders/real.so":         {Data: elfHeader()},
		"scene/not-a-binary.rib":  {Data: []byte("Sphere 1 -1 1 360\n")},
		"textures/truncated.elf":  {Data: elfHeader()[:20]},
		"textures/truncated.fat":  {Data: fatMachoHeader()[:12]},
		"textures/dir.so/inner":   {Data: []byte("a file under a directory called .so")},
		"textures/archive.dsply2": {Data: []byte("not a driver")},
	}
	var paths []string
	for name := range files {
		paths = append(paths, name)
	}
	slices.Sort(paths)
	got, err := nativeFileFlags(files, paths)
	if err != nil {
		t.Fatalf("nativeFileFlags: %v", err)
	}
	want := []NativeFlag{
		{Path: "shaders/real.so", Kind: KindELF},
		{Path: "shaders/real.so", Kind: KindLibraryName},
		{Path: "textures/LIBGEN.SO", Kind: KindLibraryName},
		{Path: "textures/driver.dsply", Kind: KindLibraryName},
		{Path: "textures/libgen.dylib", Kind: KindLibraryName},
		{Path: "textures/LIBGEN.SO.12", Kind: KindLibraryName},
		{Path: "textures/libgen.1.so", Kind: KindLibraryName},
		{Path: "textures/libgen.so", Kind: KindLibraryName},
		{Path: "textures/libgen.so.1", Kind: KindLibraryName},
		{Path: "textures/libgen.so.1.2", Kind: KindLibraryName},
		{Path: "textures/mach.dat", Kind: KindMachO},
		{Path: "textures/plain.bin", Kind: KindELF},
		{Path: "textures/universal.dat", Kind: KindMachO},
	}
	sortNative(got)
	sortNative(want)
	if len(want) == 0 || !slices.Equal(got, want) {
		t.Fatalf("flags:\n got %+v\nwant %+v", got, want)
	}
}

func TestNativeFileFlagsReportAnUnreadableFile(t *testing.T) {
	if _, err := nativeFileFlags(fstest.MapFS{}, []string{"textures/gone.bin"}); err == nil {
		t.Fatal("a listed file that cannot be opened is not an error")
	}
}

// nativeSceneRIB is a scene whose Surface names the files of dir as string parameters, so that
// collect copies each into textures/.
func nativeSceneRIB(dir string, names ...string) string {
	var params strings.Builder
	for i, name := range names {
		params.WriteString(` "string p` + string(rune('a'+i)) + `" ["` + filepath.Join(dir, name) + `"]`)
	}
	return "FrameBegin 1\n" +
		"  Display \"output/n.#3f.tif\" \"file\" \"rgba\"\n" +
		"  WorldBegin\n" +
		"    Surface \"s\"" + params.String() + "\n" +
		"  WorldEnd\n" +
		"FrameEnd\n"
}

// collectWithNativeFiles collects a scene that names an ELF file, a Mach-O file, a file named
// driver.dsply and two files that are none of them. Their contents are written at run time.
func collectWithNativeFiles(t *testing.T, install *openrender.Install) (CollectOptions, Report) {
	t.Helper()
	src := t.TempDir()
	names := []string{"plain.bin", "mach.dat", "driver.dsply", "notes.txt", "Thing.class"}
	writeTree(t, src, map[string]string{
		"plain.bin":    string(elfHeader()),
		"mach.dat":     string(machoHeader()),
		"driver.dsply": "text, but named like a driver",
		"notes.txt":    "notes",
		"Thing.class":  string(javaClassHeader()),
		"main.rib":     nativeSceneRIB(src, names...),
	})
	opts := CollectOptions{Out: filepath.Join(t.TempDir(), "bundle"), Layout: LayoutSequence, Scenes: []string{filepath.Join(src, "main.rib")}, Name: "main", OpenRenderVersion: "1.0.0-dev", Install: install}
	return opts, mustCollect(t, opts)
}

var wantNativeFiles = []NativeFlag{
	{Path: "textures/driver.dsply", Kind: KindLibraryName},
	{Path: "textures/mach.dat", Kind: KindMachO},
	{Path: "textures/plain.bin", Kind: KindELF},
}

func TestCollectFlagsNativeFiles(t *testing.T) {
	opts, report := collectWithNativeFiles(t, nil)
	if !report.Valid() {
		t.Fatalf("flagged native code does not fail verification:\n%+v", report)
	}
	m := readManifest(t, opts.Out)
	if !slices.Equal(m.Native, wantNativeFiles) {
		t.Fatalf("manifest native = %+v, want %+v", m.Native, wantNativeFiles)
	}
	if !slices.Equal(report.Native, m.Native) || len(report.Notes) != 0 {
		t.Fatalf("verify reports %+v with notes %+v, want the manifest's flags and no note", report.Native, report.Notes)
	}
	for _, want := range []string{"native elf textures/plain.bin", "native mach-o textures/mach.dat", "native library-name textures/driver.dsply"} {
		if !strings.Contains(report.Text(), want) {
			t.Errorf("the text report lacks %q:\n%s", want, report.Text())
		}
	}
}

func TestVerifyRecomputesNativeFlagsWhateverTheManifestSays(t *testing.T) {
	opts, _ := collectWithNativeFiles(t, nil)
	editManifest(t, opts.Out, func(m *Manifest) { m.Native = []NativeFlag{} })
	report, err := Verify(os.DirFS(opts.Out), nil)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !report.Valid() {
		t.Fatalf("flags and notes never fail a bundle:\n%+v", report)
	}
	if !slices.Equal(report.Native, wantNativeFiles) {
		t.Fatalf("recomputed native = %+v, want %+v", report.Native, wantNativeFiles)
	}
	if len(report.Notes) != 1 || report.Notes[0].Rule != RuleFlagsDivergence {
		t.Fatalf("notes = %+v, want one %s", report.Notes, RuleFlagsDivergence)
	}
	summary, err := Show(os.DirFS(opts.Out), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(summary.Native, wantNativeFiles) {
		t.Fatalf("show native = %+v, want the recomputed %+v", summary.Native, wantNativeFiles)
	}
}

func TestVerifyNeverOpensTheIgnoredDirectoriesForNativeCode(t *testing.T) {
	files := fixtureFiles(t)
	bundle := withManifest(t, files, nil)
	fsys := mapFS(bundle)
	fsys["output/render.so"] = &fstest.MapFile{Data: elfHeader()}
	fsys["generated/shaders/x.dylib"] = &fstest.MapFile{Data: machoHeader()}
	fsys["run/state.so"] = &fstest.MapFile{Data: elfHeader()}
	report, err := Verify(fsys, nil)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !report.Valid() || len(report.Native) != 0 {
		t.Fatalf("native code in output/, generated/ or run/ was looked at: %+v", report)
	}
	// A positive control: the same files elsewhere are flagged.
	fsys["textures/render.so"] = &fstest.MapFile{Data: elfHeader()}
	report, err = Verify(fsys, nil)
	if err != nil || len(report.Native) != 2 {
		t.Fatalf("the control file is not flagged (error %v): %+v", err, report.Native)
	}
}

func TestCollectFlagsDisplayTypesAgainstTheBuiltinListOrTheInstall(t *testing.T) {
	line := lineOf(t, readTestdata(t, "native/scene.rib"), `"mydriver"`)
	t.Run("no install: the built-in list", func(t *testing.T) {
		opts, report := collectSequence(t, "native")
		if !report.Valid() {
			t.Fatalf("collect succeeds and verifies with no install:\n%+v", report)
		}
		m := readManifest(t, opts.Out)
		if len(m.Native) != 1 {
			t.Fatalf("native = %+v, want the one display-type flag", m.Native)
		}
		got := m.Native[0]
		if got.Kind != KindDisplayType || got.Path != "scene/scene.rib" || !strings.HasPrefix(got.Statement, "scene/scene.rib:") ||
			!strings.Contains(got.Statement, `Display "output/nat.#3f.tif" "mydriver"`) || !strings.Contains(got.Statement, ":"+itoa(line)+": ") {
			t.Fatalf("flag = %+v, want a display-type flag of the Display at scene/scene.rib:%d", got, line)
		}
		if !slices.Equal(report.Native, m.Native) || len(report.Notes) != 0 {
			t.Errorf("verify reports %+v with notes %+v", report.Native, report.Notes)
		}
		if len(report.Displays) != 1 || report.Displays[0].Type != "mydriver" || report.Displays[0].Line != line {
			t.Errorf("displays = %+v, want the one Display of the scene", report.Displays)
		}
		summary, err := Show(os.DirFS(opts.Out), nil)
		if err != nil || !slices.Equal(summary.Native, m.Native) {
			t.Errorf("show native = %+v (error %v), want %+v", summary.Native, err, m.Native)
		}
	})
	t.Run("an install that ships the driver", func(t *testing.T) {
		install := installWithDrivers(t, "mydriver.dsply")
		opts := CollectOptions{
			Out: filepath.Join(t.TempDir(), "bundle"), Layout: LayoutSequence, Scenes: []string{absTestdata(t, "native/scene.rib")},
			Name: "native", OpenRenderVersion: "1.0.0-dev", Install: install,
		}
		report := mustCollect(t, opts)
		if m := readManifest(t, opts.Out); len(m.Native) != 0 || len(report.Native) != 0 || len(report.Notes) != 0 {
			t.Fatalf("a type the install ships is flagged: %+v %+v %+v", m.Native, report.Native, report.Notes)
		}
		// Verify with another install, or none, flags it, and says it differs from the manifest.
		for name, other := range map[string]*openrender.Install{"no install": nil, "an install without the driver": installWithDrivers(t)} {
			again, err := Verify(os.DirFS(opts.Out), other)
			if err != nil || !again.Valid() || len(again.Native) != 1 || len(again.Notes) != 1 || again.Notes[0].Rule != RuleFlagsDivergence {
				t.Errorf("%s: %+v (error %v), want one display-type flag, one note and a valid bundle", name, again, err)
			}
		}
	})
}

func TestVerifyDecidesDisplayTypesByTheInstallItIsGiven(t *testing.T) {
	scene := "FrameBegin 1\n  Display \"output/s.#3f.exr\" \"openexr\" \"rgba\"\n  WorldBegin\n  WorldEnd\nFrameEnd\n"
	files := sequenceBundle(t, scene, "1")
	for name, tc := range map[string]struct {
		install *openrender.Install
		flagged bool
	}{
		"no install knows openexr":              {nil, false},
		"an install that ships openexr":         {installWithDrivers(t, "openexr.dsply"), false},
		"an install without the openexr driver": {installWithDrivers(t, "rgbe.dsply"), true},
	} {
		report, err := Verify(mapFS(files), tc.install)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := len(report.Native) == 1; got != tc.flagged {
			t.Errorf("%s: native = %+v, flagged %v, want %v", name, report.Native, got, tc.flagged)
		}
		if len(report.Displays) != 1 || report.Displays[0].Type != "openexr" {
			t.Errorf("%s: displays = %+v, want the openexr Display whichever install decides", name, report.Displays)
		}
	}
}
