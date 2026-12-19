package component

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"os"
	"testing"

	"ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
)

// Regression coverage for #23617: MonkeyOCRv2 figures whose type byte
// detection missed (AVIF, SVG starting with an XML comment) or whose declared
// data-URI type was dropped (EMF) were omitted from the run media cache.
func TestPDFMonkeyOCRFigureTypes(t *testing.T) {
	avif, err := os.ReadFile("testdata/chart.avif")
	if err != nil {
		t.Fatal(err)
	}
	commentSVG := []byte(`<!-- chart --><svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"/>`)
	emf, err := os.ReadFile("../../parser/media/testdata/metafile_test.emf")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, target string
		member       string
		data         []byte
	}{
		{"avif zip member", "images/chart.avif", "chart.avif", avif},
		{"svg zip member with leading comment", "images/chart.svg", "chart.svg", commentSVG},
		{"emf data uri", "data:image/x-emf;base64," + base64.StdEncoding.EncodeToString(emf), "", emf},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			writer := zip.NewWriter(&buf)
			layout, _ := writer.Create("sample/sample.json")
			_, _ = layout.Write([]byte(`{"layouts":[{"label":"Picture","content":"![chart](` + tc.target + `)"}]}`))
			if tc.member != "" {
				file, _ := writer.Create("sample/images/" + tc.member)
				_, _ = file.Write(tc.data)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			ctx := media.WithCache(t.Context(), &materializeCache{})
			result, err := monkeyOCRv2ParseArchive(ctx, "sample.pdf", buf.Bytes(), media.NewBudget())
			if err != nil || len(result.JSON) != 1 {
				t.Fatalf("archive: %v, %v", result.JSON, err)
			}
			if err := cachePDFFigures(ctx, nil, &result); err != nil {
				t.Fatal(err)
			}
			item := result.JSON[0].ToMap()
			data, ref, err := ResolveMediaRef(ctx, item)
			if err != nil || ref == nil {
				t.Fatalf("figure not cached: item=%v ref=%v err=%v warnings=%v", item, ref, err, result.Warnings)
			}
			switch tc.name {
			case "avif zip member":
				if ref.MIME != "image/avif" || !bytes.Equal(data, tc.data) {
					t.Fatalf("avif: mime=%s bytes=%d", ref.MIME, len(data))
				}
			case "svg zip member with leading comment":
				if ref.MIME != "image/svg+xml" || !bytes.Equal(data, tc.data) {
					t.Fatalf("svg: mime=%s bytes=%d", ref.MIME, len(data))
				}
			default:
				// The EMF reaches the registered metafile transcoder and is
				// cached as PNG.
				if ref.MIME != "image/png" || !bytes.HasPrefix(data, []byte("\x89PNG")) {
					t.Fatalf("emf: mime=%s bytes=%d", ref.MIME, len(data))
				}
			}
			if item["media_omitted"] != nil || item["image"] != nil {
				t.Fatalf("figure still marked omitted or inline: %v", item)
			}
		})
	}
}

func TestPDFInlineUnknownImageStillOmitted(t *testing.T) {
	ctx := media.WithCache(t.Context(), &materializeCache{})
	for _, payload := range [][]byte{[]byte("not an image at all"), []byte("<!-- unterminated <svg/>"), []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1")} {
		result := parser.ParseResult{JSON: []parser.DocItem{parser.ImageItem{Text: "x", Image: base64.StdEncoding.EncodeToString(payload)}}}
		if err := cachePDFFigures(ctx, nil, &result); err != nil {
			t.Fatal(err)
		}
		m := result.JSON[0].ToMap()
		if m["media_ref"] != nil || m["media_omitted"] != true {
			t.Fatalf("unknown payload %q cached: %v", payload, m)
		}
	}
}
