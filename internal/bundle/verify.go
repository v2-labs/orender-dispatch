package bundle

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/openrender"
)

// ErrUnreadable reports a bundle that cannot be verified because its manifest is missing,
// unreadable or invalid.
var ErrUnreadable = errors.New("bundle: unreadable")

// Verify checks the bundle in fsys, whose root is the bundle root, against every rule of
// contracts/bundle-format.md in one pass, and reports every failure. It reads nothing outside
// fsys and never opens output/, generated/ or run/. An error means the bundle could not be
// checked at all (ErrUnreadable) or that a file could not be read.
//
// It recomputes the procedural and native-code flags from the RIB scan and the files whatever
// the manifest says (A-2): they fill Report.Procedurals and Report.Native and never fail the
// bundle, and a difference from the manifest's lists is a note. install is the openRender install
// whose display drivers decide which Display types are standard; nil means none, and the
// built-in list of contracts/bundle-format.md applies (P-28).
func Verify(fsys fs.FS, install *openrender.Install) (Report, error) {
	return verifyLimit(fsys, maxExpandedStatements, install)
}

// verifyLimit is Verify with its own bound on the statements a scene RIB may expand to.
func verifyLimit(fsys fs.FS, limit int, install *openrender.Install) (Report, error) {
	data, err := fs.ReadFile(fsys, ManifestFile)
	if err != nil {
		return Report{}, fmt.Errorf("%w: reading %s: %v", ErrUnreadable, ManifestFile, err)
	}
	manifest, err := DecodeManifest(data)
	if err != nil {
		return Report{}, fmt.Errorf("%w: %s: %v", ErrUnreadable, ManifestFile, err)
	}
	actual, unreadable, err := scanFiles(fsys)
	if err != nil {
		return Report{}, err
	}
	var report Report
	compareFiles(&report, manifest, actual)
	for _, name := range unreadable {
		report.Unreferenced = append(report.Unreferenced, name)
		report.RuleViolations = append(report.RuleViolations, Violation{Rule: RulePathCharacter, File: name,
			Message: "the path is not valid UTF-8, or has an empty or dot component"})
	}
	slices.Sort(report.Unreferenced)
	if err := checkContents(fsys, manifest, actual, &report, limit, install); err != nil {
		return Report{}, err
	}
	sortFindings(&report)
	return report, nil
}

// compareFiles fills the missing, changed and unreferenced lists of report by comparing the
// manifest with the files found. Neither manifest.json, which does not list itself, nor an
// asset_references.json that the manifest does not list is unreferenced.
func compareFiles(report *Report, manifest Manifest, actual []FileEntry) {
	found := make(map[string]FileEntry, len(actual))
	for _, entry := range actual {
		found[entry.Path] = entry
	}
	listed := make(map[string]bool, len(manifest.Files))
	for _, want := range manifest.Files {
		listed[want.Path] = true
		got, ok := found[want.Path]
		switch {
		case !ok:
			report.Missing = append(report.Missing, want.Path)
		case got.Size != want.Size || got.SHA256 != want.SHA256:
			report.Changed = append(report.Changed, want.Path)
		}
	}
	for _, entry := range actual {
		if listed[entry.Path] || entry.Path == ManifestFile || entry.Path == AssetReferencesFile {
			continue
		}
		report.Unreferenced = append(report.Unreferenced, entry.Path)
	}
	slices.Sort(report.Missing)
	slices.Sort(report.Changed)
	slices.Sort(report.Unreferenced)
}

// The rule ids of the verification rules that are neither file rules nor Display rules.
const (
	RuleSequenceWithoutFrameBegin = "sequence-without-framebegin"
	RuleOutputCollision           = "output-collision"
	RuleMakeStatement             = "make-statement"
	RulePathCharacter             = "path-character"
	RuleArchiveNameLength         = "archive-name-length"
	RuleBinaryRIB                 = "binary-rib"
	RuleFramesMismatch            = "frames-mismatch"
	// RuleRIBSyntax is added to the contract's table: a RIB that is not binary and does not
	// parse.
	RuleRIBSyntax = "rib-syntax"
	// RuleArchiveExpansion is added too: the archives of a scene RIB expand to more than
	// maxExpandedStatements statements, or read each other without end.
	RuleArchiveExpansion = "archive-expansion"
	// RuleFlagsDivergence is the one note: the flags recomputed from the scene and the files
	// differ from the manifest's lists (A-2). It never fails a bundle.
	RuleFlagsDivergence = "flags-divergence"
)

// sortFindings puts the findings in one stable order: by file, then line, then rule.
func sortFindings(report *Report) {
	slices.SortStableFunc(report.RuleViolations, func(a, b Violation) int {
		return cmp.Or(strings.Compare(a.File, b.File), a.Line-b.Line, strings.Compare(a.Rule, b.Rule), strings.Compare(a.Message, b.Message))
	})
	slices.SortStableFunc(report.AbsolutePaths, func(a, b AbsolutePath) int {
		return cmp.Or(strings.Compare(a.File, b.File), a.Line-b.Line, strings.Compare(a.Path, b.Path))
	})
}
