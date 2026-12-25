package main

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Automattic/go-search-replace/searchreplace"
)

func TestReadFullLineJoinsFragmentsAndAddsNewline(t *testing.T) {
	oldMax := maxLineSize
	maxLineSize = 1024
	t.Cleanup(func() {
		maxLineSize = oldMax
	})

	// A small reader buffer forces ReadLine to return multiple fragments.
	r := bufio.NewReaderSize(strings.NewReader("abcdefghijklmnop\nnext\n"), 4)

	line, err := readFullLine(r)
	if err != nil {
		t.Fatalf("readFullLine() unexpected error: %v", err)
	}

	if got, want := string(line), "abcdefghijklmnop\n"; got != want {
		t.Fatalf("readFullLine() mismatch, got %q want %q", got, want)
	}

	line, err = readFullLine(r)
	if err != nil {
		t.Fatalf("readFullLine() unexpected error on second line: %v", err)
	}
	if got, want := string(line), "next\n"; got != want {
		t.Fatalf("second line mismatch, got %q want %q", got, want)
	}
}

func TestReadFullLineEnforcesMaxLineSize(t *testing.T) {
	oldMax := maxLineSize
	maxLineSize = 8
	t.Cleanup(func() {
		maxLineSize = oldMax
	})

	r := bufio.NewReaderSize(strings.NewReader("123456789\n"), 4)

	line, err := readFullLine(r)
	if err == nil {
		t.Fatalf("readFullLine() expected size error, got line %q", string(line))
	}
	if !strings.Contains(err.Error(), "line exceeds maximum size") {
		t.Fatalf("readFullLine() wrong error: %v", err)
	}
}

func TestReadFullLineAllowsExactlyMaxLineSize(t *testing.T) {
	oldMax := maxLineSize
	maxLineSize = 8
	t.Cleanup(func() {
		maxLineSize = oldMax
	})

	r := bufio.NewReaderSize(strings.NewReader("12345678\n"), 4)

	line, err := readFullLine(r)
	if err != nil {
		t.Fatalf("readFullLine() unexpected error: %v", err)
	}
	if got, want := string(line), "12345678\n"; got != want {
		t.Fatalf("readFullLine() mismatch, got %q want %q", got, want)
	}
}

func TestReadFullLineEOFWithoutTrailingNewlineReturnsDataThenEOF(t *testing.T) {
	oldMax := maxLineSize
	maxLineSize = 1024
	t.Cleanup(func() {
		maxLineSize = oldMax
	})

	r := bufio.NewReaderSize(strings.NewReader("tail-without-newline"), 4)

	line, err := readFullLine(r)
	if err != nil {
		t.Fatalf("readFullLine() unexpected error: %v", err)
	}
	if got, want := string(line), "tail-without-newline\n"; got != want {
		t.Fatalf("readFullLine() mismatch, got %q want %q", got, want)
	}

	line, err = readFullLine(r)
	if err != io.EOF {
		t.Fatalf("second readFullLine() error = %v, want %v", err, io.EOF)
	}
	if len(line) != 0 {
		t.Fatalf("second readFullLine() should return no bytes on EOF, got %q", string(line))
	}
}

func TestValidInput(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		length int
		want   bool
	}{
		{name: "valid URL-like input", in: "https://a-b.c/d_1", length: minInLength, want: true},
		{name: "valid short output", in: "ab", length: minOutLength, want: true},
		{name: "too short", in: "abc", length: minInLength, want: false},
		{name: "invalid character", in: "https://example.com?q=1", length: minInLength, want: false},
		{name: "bad pattern with word colon digits colon", in: "abcx:12:", length: minInLength, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := validInput(tc.in, tc.length)
			if got != tc.want {
				t.Fatalf("validInput(%q, %d) = %v, want %v", tc.in, tc.length, got, tc.want)
			}
		})
	}
}

func TestFromEntriesContainsRegexMatchesAndOptimizesDoubleSlashPrefix(t *testing.T) {
	replacements := []*searchreplace.Replacement{
		{From: []byte("//old.example/path"), To: []byte("new-a")},
		{From: []byte("//cdn.example/static"), To: []byte("new-b")},
	}

	re := fromEntriesContainsRegex(replacements)

	if got, wantPrefix := re.String(), `//(?:`; !strings.HasPrefix(got, wantPrefix) {
		t.Fatalf("expected optimized regex to start with %q, got %q", wantPrefix, got)
	}

	if !re.MatchString("prefix //old.example/path suffix") {
		t.Fatalf("optimized regex should match first from entry")
	}
	if !re.MatchString("prefix //cdn.example/static suffix") {
		t.Fatalf("optimized regex should match second from entry")
	}
	if re.MatchString("prefix old.example/path suffix") {
		t.Fatalf("optimized regex should not match without the // prefix")
	}
}

func TestFromEntriesContainsRegexMatchesWithoutOptimization(t *testing.T) {
	replacements := []*searchreplace.Replacement{
		{From: []byte("abc.example"), To: []byte("x")},
		{From: []byte("//cdn.example/static"), To: []byte("y")},
	}

	re := fromEntriesContainsRegex(replacements)

	if strings.HasPrefix(re.String(), `//(?:`) {
		t.Fatalf("did not expect optimization when not all from entries start with //: %q", re.String())
	}

	if !re.MatchString("start abc.example end") {
		t.Fatalf("regex should match non-slash from entry")
	}
	if !re.MatchString("start //cdn.example/static end") {
		t.Fatalf("regex should match slash-prefixed from entry")
	}
}

func TestPrefilterAndReplaceInteraction(t *testing.T) {
	replacements := []*searchreplace.Replacement{
		{From: []byte("//cdn.example/static"), To: []byte("//assets.example/static")},
	}

	hasReplacements := len(replacements) > 0
	re := fromEntriesContainsRegex(replacements)

	apply := func(in string) string {
		line := []byte(in)
		if hasReplacements && re.Match(line) {
			replaced := searchreplace.FixLine(&line, replacements)
			return string(*replaced)
		}
		return string(line)
	}

	if got, want := apply("INSERT INTO t VALUES ('//cdn.example/static/file.js');\n"), "INSERT INTO t VALUES ('//assets.example/static/file.js');\n"; got != want {
		t.Fatalf("replacement mismatch, got %q want %q", got, want)
	}

	nearMiss := "INSERT INTO t VALUES ('//cdn.example/statik/file.js');\n"
	if got := apply(nearMiss); got != nearMiss {
		t.Fatalf("near-miss line should not be changed, got %q want %q", got, nearMiss)
	}

	nonMatch := "INSERT INTO t VALUES ('//api.example/static/file.js');\n"
	if got := apply(nonMatch); got != nonMatch {
		t.Fatalf("non-match line should not be changed, got %q want %q", got, nonMatch)
	}
}

func TestFromEntriesContainsRegexGuardsAgainstMetacharacterFalsePositives(t *testing.T) {
	replacements := []*searchreplace.Replacement{
		{From: []byte("a+b(c).js?x=1"), To: []byte("ignored")},
		{From: []byte("foo.bar/baz"), To: []byte("ignored")},
	}

	re := fromEntriesContainsRegex(replacements)

	if !re.MatchString("prefix a+b(c).js?x=1 suffix") {
		t.Fatalf("regex should match literal metacharacter-containing from entry")
	}
	if re.MatchString("prefix aaabcc.jsax=1 suffix") {
		t.Fatalf("regex should not treat metacharacters as regex operators")
	}

	if !re.MatchString("prefix foo.bar/baz suffix") {
		t.Fatalf("regex should match literal dotted path")
	}
	if re.MatchString("prefix fooXbar/baz suffix") {
		t.Fatalf("regex should not match near-miss dotted path")
	}
}

func useTestSizes(t *testing.T) {
	t.Helper()

	oldBufferSize, oldMax := bufferSize, maxLineSize
	bufferSize, maxLineSize = 4096, 1024*1024
	t.Cleanup(func() {
		bufferSize, maxLineSize = oldBufferSize, oldMax
	})
}

func runSplitStream(t *testing.T, stream string, replacements []*searchreplace.Replacement) string {
	t.Helper()

	useTestSizes(t)

	outputDir := t.TempDir()
	if err := splitStream(strings.NewReader(stream), outputDir, replacements); err != nil {
		t.Fatalf("splitStream() unexpected error: %v", err)
	}

	return outputDir
}

func readOutputFile(t *testing.T, outputDir, name string) string {
	t.Helper()

	content, err := os.ReadFile(filepath.Join(outputDir, name))
	if err != nil {
		t.Fatalf("reading %s: %v", name, err)
	}

	return string(content)
}

func listOutputFiles(t *testing.T, outputDir string) []string {
	t.Helper()

	entries, err := os.ReadDir(outputDir)
	if err != nil {
		t.Fatalf("reading output dir: %v", err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}

	return names
}

func TestValidSectionName(t *testing.T) {
	tests := []struct {
		label string
		name  string
		want  bool
	}{
		{label: "empty"},
		{label: "dot", name: "."},
		{label: "dot dot", name: ".."},
		{label: "forward slash", name: "dir/file.sql"},
		{label: "backslash", name: `dir\file.sql`},
		{label: "NUL", name: "name\x00.sql"},
		{label: "leading dot", name: ".metadata", want: true},
		{label: "consecutive dots", name: "db..table.00000.sql", want: true},
	}

	for _, tc := range tests {
		t.Run(tc.label, func(t *testing.T) {
			if got := validSectionName(tc.name); got != tc.want {
				t.Fatalf("validSectionName(%q) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestSplitStreamRejectsInvalidSectionNamesWithoutOutput(t *testing.T) {
	useTestSizes(t)

	for _, tc := range []struct {
		label string
		name  string
	}{
		{label: "dot", name: "."},
		{label: "nested name", name: "dir/file.sql"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			outputDir := t.TempDir()
			stream := "-- " + tc.name + " 0\n"
			err := splitStream(strings.NewReader(stream), outputDir, nil)
			want := "invalid section name " + strconv.Quote(tc.name)
			if err == nil || err.Error() != want {
				t.Errorf("splitStream() error = %v, want %q", err, want)
			}
			if got := listOutputFiles(t, outputDir); len(got) != 0 {
				t.Errorf("output files = %v, want none", got)
			}
		})
	}
}

func TestSplitStreamBoundsInvalidNameDiagnostic(t *testing.T) {
	useTestSizes(t)

	outputDir := t.TempDir()
	// The 48-byte preview cutoff falls inside a three-byte rune.
	const prefix = "section-x\x00雪"
	name := prefix + strings.Repeat("雪", 2048) + ".sql"
	stream := "-- " + name + " 0\n"

	err := splitStream(strings.NewReader(stream), outputDir, nil)
	if got := listOutputFiles(t, outputDir); len(got) != 0 {
		t.Errorf("output files = %v, want none", got)
	}

	const diagnosticPrefix = "invalid section name "
	if err == nil || !strings.HasPrefix(err.Error(), diagnosticPrefix) {
		t.Fatal("splitStream() did not return an invalid section name diagnostic")
	}
	message := err.Error()
	if len(message) > 256 {
		t.Fatalf("expected a short diagnostic; got %d bytes", len(message))
	}

	detail := strings.TrimPrefix(message, diagnosticPrefix)
	quoted, err := strconv.QuotedPrefix(detail)
	if err != nil {
		t.Fatalf("invalid quoted section name: %q", message)
	}
	if suffix := strings.TrimPrefix(detail, quoted); suffix != "..." {
		t.Errorf("expected only a truncation marker after the quoted name; got %q", suffix)
	}
	if !strings.Contains(quoted, `\x00`) || strings.ContainsRune(message, '\x00') {
		t.Errorf("expected NUL to appear only as an escape: %q", quoted)
	}
	preview, err := strconv.Unquote(quoted)
	if err != nil || !utf8.ValidString(preview) ||
		!strings.HasPrefix(preview, prefix) || !strings.HasPrefix(name, preview) {
		t.Errorf("expected a quoted, valid UTF-8 prefix of the section name; got %q", quoted)
	}
}

func TestSplitStreamRejectsInvalidSectionSizesWithoutOutput(t *testing.T) {
	useTestSizes(t)

	tests := []struct {
		name       string
		size       string
		wantErr    error
		wantDetail string
	}{
		{name: "numeric suffix", size: "12bytes", wantErr: strconv.ErrSyntax},
		{name: "nondecimal base", size: "0x10", wantErr: strconv.ErrSyntax},
		{name: "uint64 overflow", size: "18446744073709551616", wantErr: strconv.ErrRange},
		{name: "extra field", size: "12 extra", wantDetail: "unexpected extra fields"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outputDir := t.TempDir()
			stream := "-- db.table.00000.sql " + tc.size + "\nSELECT 1;\n"
			err := splitStream(strings.NewReader(stream), outputDir, nil)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Errorf("splitStream() error = %v, want %v", err, tc.wantErr)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantDetail) {
				t.Errorf("splitStream() error = %v, want %q", err, tc.wantDetail)
			}
			if got := listOutputFiles(t, outputDir); len(got) != 0 {
				t.Errorf("output files = %v, want none", got)
			}
		})
	}
}

func TestSplitStreamBoundsInvalidSizeDiagnostic(t *testing.T) {
	useTestSizes(t)

	for _, tc := range []struct {
		name string
		fill string
	}{
		{name: "ascii", fill: "a"},
		{name: "escaped", fill: "\x1b"},
		{name: "multibyte", fill: "雪"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := "section-" + strings.Repeat(tc.fill, 2048) + "-name-tail.sql"
			size := "1" + strings.Repeat("b", 2048) + "-size-tail"
			stream := "-- " + name + " " + size + "\n"

			err := splitStream(strings.NewReader(stream), t.TempDir(), nil)
			if !errors.Is(err, strconv.ErrSyntax) {
				t.Fatal("splitStream() did not return a size syntax error")
			}
			message := err.Error()
			if len(message) > 256 {
				t.Fatalf("expected a short diagnostic; got %d bytes", len(message))
			}

			start := strings.IndexByte(message, '"')
			if start < 0 {
				t.Fatalf("missing quoted section name: %q", message)
			}
			quoted, err := strconv.QuotedPrefix(message[start:])
			if err != nil {
				t.Fatalf("invalid quoted section name: %q", message)
			}
			preview, err := strconv.Unquote(quoted)
			if err != nil || !utf8.ValidString(preview) ||
				!strings.HasPrefix(preview, "section-"+tc.fill) || !strings.HasPrefix(name, preview) {
				t.Fatalf("expected a valid UTF-8 prefix of the section name; got %q", preview)
			}
			if tc.name == "escaped" && (!strings.Contains(quoted, `\x1b`) || strings.ContainsRune(message, '\x1b')) {
				t.Errorf("expected the control character to appear only as an escape: %q", message)
			}
		})
	}
}

func TestSplitStreamRejectsInvalidHeaderWithoutFlushingCurrentSection(t *testing.T) {
	useTestSizes(t)

	outputDir := t.TempDir()
	stream := "-- finished.sql 10\nSELECT 1;\n" +
		"-- active.sql 10\nSELECT 2;\n" +
		"-- next.sql 12bytes\n"

	err := splitStream(strings.NewReader(stream), outputDir, nil)
	if !errors.Is(err, strconv.ErrSyntax) {
		t.Errorf("splitStream() error = %v, want %v", err, strconv.ErrSyntax)
	}
	if got := listOutputFiles(t, outputDir); strings.Join(got, ",") != "active.sql,finished.sql" {
		t.Fatalf("output files = %v, want active.sql and finished.sql", got)
	}
	if got := readOutputFile(t, outputDir, "finished.sql"); got != "SELECT 1;\n" {
		t.Errorf("finished section = %q, want SELECT 1 followed by a newline", got)
	}
	if got := readOutputFile(t, outputDir, "active.sql"); got != "" {
		t.Errorf("active section = %q, want no buffered content flushed", got)
	}
}

func TestSplitStreamAcceptsSizeBoundariesAndSkipsOrdinaryComments(t *testing.T) {
	stream := "-- ordinary comment before a section\n" +
		"-- db..table.00000.sql 0 \t\n" +
		"SELECT 1;\n-- ordinary comment inside a section\n-- offset -1\n-- offset +1\nSELECT 2;\n" +
		"-- db.table.00001.sql 18446744073709551615\nSELECT 3;\n"

	outputDir := runSplitStream(t, stream, nil)
	if got := listOutputFiles(t, outputDir); strings.Join(got, ",") != "db..table.00000.sql,db.table.00001.sql" {
		t.Fatalf("output files = %v, want both dotted basenames", got)
	}
	if got, want := readOutputFile(t, outputDir, "db..table.00000.sql"), "SELECT 1;\nSELECT 2;\n"; got != want {
		t.Errorf("zero declared size section = %q, want %q", got, want)
	}
	if got, want := readOutputFile(t, outputDir, "db.table.00001.sql"), "SELECT 3;\n"; got != want {
		t.Errorf("maximum declared size section = %q, want %q", got, want)
	}
}

const testHeader = "# Started dump at: 2026-10-16 15:23:56\n[config]\nquote-character = BACKTICK\n\n[myloader_session_variables]\nSQL_MODE='NO_AUTO_VALUE_ON_ZERO' /*!40101\n"

func TestSplitStreamMergesMetadataHeaderIntoMetadata(t *testing.T) {
	stream := "-- metadata.header 120\n" + testHeader +
		"-- db-schema-create.sql 40\nCREATE DATABASE `db` /* //old.example */;\n" +
		"-- db.wp_posts-schema.sql 40\nCREATE TABLE `wp_posts` (`guid` varchar(255));\n" +
		"-- db.wp_posts.00000.sql 60\nINSERT INTO `wp_posts` VALUES ('https://old.example/1');\n" +
		"-- metadata 60\n[`db`.`wp_posts`]\nreal_table_name=wp_posts\nrows = 1\n\n[config]\nnum-sequences = 0\n"

	replacements := []*searchreplace.Replacement{
		{From: []byte("//old.example"), To: []byte("//new.example")},
	}

	outputDir := runSplitStream(t, stream, replacements)

	wantFiles := []string{"db-schema-create.sql", "db.wp_posts-schema.sql", "db.wp_posts.00000.sql", "metadata"}
	if got := listOutputFiles(t, outputDir); strings.Join(got, ",") != strings.Join(wantFiles, ",") {
		t.Fatalf("output files = %v, want %v", got, wantFiles)
	}

	wantMetadata := testHeader + "[`db`.`wp_posts`]\nreal_table_name=wp_posts\nrows = 1\n\n[config]\nnum-sequences = 0\n"
	if got := readOutputFile(t, outputDir, "metadata"); got != wantMetadata {
		t.Fatalf("metadata mismatch, got %q want %q", got, wantMetadata)
	}

	if got, want := readOutputFile(t, outputDir, "db.wp_posts.00000.sql"), "INSERT INTO `wp_posts` VALUES ('https://new.example/1');\n"; got != want {
		t.Fatalf("data file mismatch, got %q want %q", got, want)
	}

	// Replacements only apply to data files.
	if got, want := readOutputFile(t, outputDir, "db-schema-create.sql"), "CREATE DATABASE `db` /* //old.example */;\n"; got != want {
		t.Fatalf("schema file mismatch, got %q want %q", got, want)
	}
}

func TestSplitStreamKeepsMetadataHeaderWithoutMetadata(t *testing.T) {
	stream := "-- metadata.header 120\n" + testHeader +
		"-- db.wp_posts.00000.sql 30\nINSERT INTO `wp_posts` VALUES (1);\n"

	outputDir := runSplitStream(t, stream, nil)

	if got := readOutputFile(t, outputDir, "metadata.header"); got != testHeader {
		t.Fatalf("metadata.header mismatch, got %q want %q", got, testHeader)
	}
	if _, err := os.Stat(filepath.Join(outputDir, "metadata")); !os.IsNotExist(err) {
		t.Fatalf("metadata should not be created, stat error: %v", err)
	}
}

func TestSplitStreamTruncatesExistingFiles(t *testing.T) {
	useTestSizes(t)

	outputDir := t.TempDir()
	stale := filepath.Join(outputDir, "db.wp_posts.00000.sql")
	if err := os.WriteFile(stale, []byte(strings.Repeat("stale content ", 10)), 0644); err != nil {
		t.Fatalf("writing stale file: %v", err)
	}

	stream := "-- db.wp_posts.00000.sql 30\nINSERT INTO `wp_posts` VALUES (1);\n"
	if err := splitStream(strings.NewReader(stream), outputDir, nil); err != nil {
		t.Fatalf("splitStream() unexpected error: %v", err)
	}

	if got, want := readOutputFile(t, outputDir, "db.wp_posts.00000.sql"), "INSERT INTO `wp_posts` VALUES (1);\n"; got != want {
		t.Fatalf("data file mismatch, got %q want %q", got, want)
	}
}

func TestSplitStreamReturnsErrorWhenOutputDirIsMissing(t *testing.T) {
	useTestSizes(t)

	missingDir := filepath.Join(t.TempDir(), "missing")

	err := splitStream(strings.NewReader("-- db.wp_posts.00000.sql 30\nINSERT INTO `wp_posts` VALUES (1);\n"), missingDir, nil)
	if err == nil || !strings.Contains(err.Error(), "error opening file") {
		t.Fatalf("splitStream() error = %v, want an error opening file", err)
	}
}

func TestSplitStreamKeepsMetadataHeaderThatComesAfterMetadata(t *testing.T) {
	metadata := "[`db`.`wp_posts`]\nreal_table_name=wp_posts\n"
	stream := "-- metadata 40\n" + metadata + "-- metadata.header 120\n" + testHeader

	outputDir := runSplitStream(t, stream, nil)

	if got := readOutputFile(t, outputDir, "metadata"); got != metadata {
		t.Fatalf("metadata mismatch, got %q want %q", got, metadata)
	}
	if got := readOutputFile(t, outputDir, "metadata.header"); got != testHeader {
		t.Fatalf("metadata.header mismatch, got %q want %q", got, testHeader)
	}
}

func TestSplitStreamKeepsEmptyMetadataHeaderWithoutMetadata(t *testing.T) {
	outputDir := runSplitStream(t, "-- metadata.header 0\n", nil)

	if got := readOutputFile(t, outputDir, "metadata.header"); got != "" {
		t.Fatalf("metadata.header should be empty, got %q", got)
	}
}

func TestSplitStreamDropsNonMarkerCommentLines(t *testing.T) {
	stream := "-- db.wp_posts.00000.sql 60\n" +
		"-- not a file marker\n" +
		"INSERT INTO `wp_posts` VALUES (1);\n" +
		"-- metadata.header 120\n" + testHeader +
		"-- another comment\n" +
		"-- metadata 20\n[config]\nnum-sequences = 0\n"

	outputDir := runSplitStream(t, stream, nil)

	if got, want := readOutputFile(t, outputDir, "db.wp_posts.00000.sql"), "INSERT INTO `wp_posts` VALUES (1);\n"; got != want {
		t.Fatalf("data file mismatch, got %q want %q", got, want)
	}
	if got, want := readOutputFile(t, outputDir, "metadata"), testHeader+"[config]\nnum-sequences = 0\n"; got != want {
		t.Fatalf("metadata mismatch, got %q want %q", got, want)
	}
}

func TestSplitStreamPassesPartialMetadataThrough(t *testing.T) {
	partial := "[`db`.`wp_posts`]\nreal_table_name=wp_posts\nrows = 1\n"
	stream := "-- metadata.header 120\n" + testHeader +
		"-- metadata.partial.0 50\n" + partial +
		"-- metadata 20\n[config]\nnum-sequences = 0\n"

	outputDir := runSplitStream(t, stream, nil)

	if got := readOutputFile(t, outputDir, "metadata.partial.0"); got != partial {
		t.Fatalf("metadata.partial.0 mismatch, got %q want %q", got, partial)
	}
	if got, want := readOutputFile(t, outputDir, "metadata"), testHeader+"[config]\nnum-sequences = 0\n"; got != want {
		t.Fatalf("metadata mismatch, got %q want %q", got, want)
	}
}
