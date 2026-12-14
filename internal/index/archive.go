package index

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"
)

// Safe reading of source archives (zip and tar.gz) from an upload, a script or a Git host. Nothing from an archive
// is ever written to disk: entries are read into memory as text, within limits. An archive with an entry that tries
// to leave the tree (absolute path, ".."), or that is a link or a device, is refused as a whole. Oversized and
// unsupported files are skipped and reported.

const (
	maxArchivePath  = 400
	maxReported     = 50
	expansionFactor = 20 // total unpacked bytes read, relative to the archive size limit (decompression bombs)
)

// ArchiveLimits bound what one archive may hold.
type ArchiveLimits struct {
	ArchiveMB    int // the archive itself
	ArchiveFiles int // entries in it
	FileMB       int // one source file
}

// ArchiveError refuses an archive; the message is safe to show to the sender.
type ArchiveError string

func (e ArchiveError) Error() string { return string(e) }

func archiveErrorf(format string, args ...any) ArchiveError {
	return ArchiveError(fmt.Sprintf(format, args...))
}

// Skipped is a file of an archive that was not indexed, and why.
type Skipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// ArchiveReport says what an archive held: indexed source files, skipped files (the first 50) and entries read.
type ArchiveReport struct {
	Files        int       `json:"files"`
	Skipped      []Skipped `json:"skipped"`
	SkippedTotal int       `json:"skipped_total"`
	Entries      int       `json:"entries"`
}

// Archive is what an archive yields: source files and build files by path, and the report.
type Archive struct {
	Sources, Build map[string]string
	Report         ArchiveReport
}

func cutName(s string) string {
	if utf8.RuneCountInString(s) > 80 {
		return string([]rune(s)[:80])
	}
	return s
}

// safePath is an entry's path inside the tree, or an error when it would leave it.
func safePath(name string) (string, error) {
	p := strings.ReplaceAll(name, `\`, "/")
	bad := archiveErrorf("unsafe path in archive: %s", pyReprString(cutName(name)))
	if p == "" || utf8.RuneCountInString(p) > maxArchivePath || strings.HasPrefix(p, "/") || len(p) > 1 && p[1] == ':' ||
		strings.Contains(p, "\x00") {
		return "", bad
	}
	var parts []string
	for _, x := range strings.Split(p, "/") {
		switch x {
		case "", ".":
		case "..":
			return "", bad
		default:
			parts = append(parts, x)
		}
	}
	if len(parts) == 0 {
		return "", bad
	}
	return strings.Join(parts, "/"), nil
}

// pyReprString quotes a string as the Python era's messages did ('...').
func pyReprString(s string) string {
	q := strings.ReplaceAll(s, `\`, `\\`)
	return "'" + strings.ReplaceAll(q, "'", `\'`) + "'"
}

type collector struct {
	ext       Extractor
	lim       ArchiveLimits
	strip     bool
	paths     []string
	files     map[string][]byte
	rep       ArchiveReport
	total     int64
	maxTotal  int64
	maxFile   int64
	skipDirs  []string
	extension []string
}

func (c *collector) count() error {
	c.rep.Entries++
	if c.rep.Entries > c.lim.ArchiveFiles {
		return archiveErrorf("archive has more than %d entries", c.lim.ArchiveFiles)
	}
	return nil
}

func (c *collector) handles(path string) bool {
	lower := strings.ToLower(path)
	return slices.ContainsFunc(c.extension, func(x string) bool { return strings.HasSuffix(lower, x) })
}

func (c *collector) wanted(path string) bool { return c.handles(path) || IsBuildFile(path) }

func (c *collector) skip(path, why string) {
	c.rep.SkippedTotal++
	if len(c.rep.Skipped) < maxReported {
		c.rep.Skipped = append(c.rep.Skipped, Skipped{Path: path, Reason: why})
	}
}

func (c *collector) add(path string, r io.Reader) error {
	data, err := io.ReadAll(io.LimitReader(r, c.maxFile+1))
	if err != nil {
		return archiveErrorf("cannot read %s from the archive", pyReprString(cutName(path)))
	}
	c.total += int64(len(data))
	if c.total > c.maxTotal {
		return ArchiveError("archive unpacks to more data than allowed")
	}
	if int64(len(data)) > c.maxFile {
		c.skip(path, fmt.Sprintf("larger than %d MB", c.lim.FileMB))
		return nil
	}
	if _, dup := c.files[path]; !dup {
		c.paths = append(c.paths, path)
	}
	c.files[path] = data
	return nil
}

func (c *collector) result() Archive {
	paths := c.paths
	rename := map[string]string{}
	if c.strip && len(paths) > 0 { // archives from Git hosts wrap everything in one folder
		root, _, _ := strings.Cut(paths[0], "/")
		one := true
		for _, p := range paths {
			r, _, ok := strings.Cut(p, "/")
			one = one && ok && r == root
		}
		if one {
			for _, p := range paths {
				_, rest, _ := strings.Cut(p, "/")
				rename[p] = rest
			}
		}
	}
	a := Archive{Sources: map[string]string{}, Build: map[string]string{}}
	for _, p := range paths {
		data := c.files[p]
		if r, ok := rename[p]; ok {
			p = r
		}
		dirs := strings.Split(p, "/")
		if slices.ContainsFunc(dirs[:len(dirs)-1], func(d string) bool { return slices.Contains(c.skipDirs, d) }) {
			c.skip(p, "build output")
			continue
		}
		if c.handles(p) {
			a.Sources[p] = decodeText(data)
		} else {
			a.Build[p] = decodeText(data)
		}
	}
	c.rep.Files = len(a.Sources)
	a.Report = c.rep
	if a.Report.Skipped == nil {
		a.Report.Skipped = []Skipped{}
	}
	return a
}

// decodeText reads bytes as UTF-8, each invalid byte replaced by U+FFFD.
func decodeText(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		sb.WriteRune(r)
		b = b[n:]
	}
	return sb.String()
}

// ReadArchive reads the source and build files of a zip or gzip-compressed tar archive for one language. strip
// drops a single folder that wraps every file (archives from Git hosts).
func ReadArchive(r io.Reader, language string, lim ArchiveLimits, strip bool) (Archive, error) {
	max := int64(lim.ArchiveMB) << 20
	data, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return Archive{}, err
	}
	if int64(len(data)) > max {
		return Archive{}, archiveErrorf("archive is larger than %d MB", lim.ArchiveMB)
	}
	ext, ok := ForLanguage(language)
	if !ok {
		return Archive{}, archiveErrorf("unsupported language: %s", language)
	}
	c := &collector{ext: ext, lim: lim, strip: strip, files: map[string][]byte{}, maxTotal: max * expansionFactor,
		maxFile: int64(lim.FileMB) << 20, skipDirs: ext.SkipDirs(), extension: ext.Extensions()}
	switch {
	case bytes.HasPrefix(data, []byte("PK\x03\x04")) || bytes.HasPrefix(data, []byte("PK\x05\x06")):
		err = readZip(data, c)
	case bytes.HasPrefix(data, []byte{0x1f, 0x8b}):
		err = readTar(data, c)
	default:
		err = ArchiveError("not a zip or tar.gz archive")
	}
	if err != nil {
		return Archive{}, err
	}
	return c.result(), nil
}

// Unix file types in a zip entry's external attributes.
const (
	sIFMT   = 0o170000
	sIFLNK  = 0o120000
	sIFCHR  = 0o020000
	sIFBLK  = 0o060000
	sIFIFO  = 0o010000
	sIFSOCK = 0o140000
)

func readZip(data []byte, c *collector) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) { // paths are checked below, for every entry
		return ArchiveError("the zip archive cannot be read")
	}
	for _, f := range zr.File {
		if err := c.count(); err != nil {
			return err
		}
		switch (f.ExternalAttrs >> 16) & sIFMT {
		case sIFLNK, sIFCHR, sIFBLK, sIFIFO, sIFSOCK:
			return archiveErrorf("archive contains a link or device: %s", pyReprString(cutName(f.Name)))
		}
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		path, err := safePath(f.Name)
		if err != nil {
			return err
		}
		if f.Flags&0x1 != 0 {
			return ArchiveError("encrypted archives are not supported")
		}
		if !c.wanted(path) {
			c.skip(path, "not a source file")
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return archiveErrorf("cannot read %s from the archive", pyReprString(cutName(path)))
		}
		err = c.add(path, rc)
		_ = rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func readTar(data []byte, c *collector) error {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return ArchiveError("the tar.gz archive cannot be read")
	}
	tr := tar.NewReader(gz) // stream mode: never seeks, never follows links
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return ArchiveError("the tar.gz archive cannot be read")
		}
		if err := c.count(); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg, tar.TypeRegA: //nolint:staticcheck // SA1019: old archives still use '\x00'
		default:
			return archiveErrorf("archive contains a link or device: %s", pyReprString(cutName(h.Name)))
		}
		path, err := safePath(h.Name)
		if err != nil {
			return err
		}
		if !c.wanted(path) {
			c.skip(path, "not a source file")
			continue
		}
		if err := c.add(path, tr); err != nil {
			var ae ArchiveError
			if errors.As(err, &ae) && !strings.HasPrefix(string(ae), "cannot read") {
				return err
			}
			return ArchiveError("the tar.gz archive cannot be read")
		}
	}
}
