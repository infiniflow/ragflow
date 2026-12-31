//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

//go:build cgo

// Package pdfium renders PDF pages using libpdfium (statically linked
// at build time via CGO_LDFLAGS). It exists solely to replace pdf_oxide's
// RenderPageRaw for use cases where image quality matters for downstream
// OCR/DLA — pdf_oxide still handles all text/char/table extraction.
//
// The linker flags live in the preamble below, one directive per OS, and the
// other files in the package carry none: cgo merges them all, and -ldl/-lpthread
// do not exist in the MinGW toolchain Windows builds with.
package pdfium

/*
#cgo linux LDFLAGS: -lm -lpthread -ldl
#cgo darwin LDFLAGS: -lm -lpthread
#cgo windows LDFLAGS: -lm

#include <stdint.h>
#include <stdlib.h>
#include <string.h>

typedef struct FPDF_DOCUMENT__  { int unused; } *FPDF_DOCUMENT;
typedef struct FPDF_PAGE__     { int unused; } *FPDF_PAGE;
typedef struct FPDF_BITMAP__   { int unused; } *FPDF_BITMAP;
typedef struct FPDF_BOOKMARK__ { int unused; } *FPDF_BOOKMARK;
typedef struct FPDF_DEST__     { int unused; } *FPDF_DEST;

extern void          FPDF_InitLibrary(void);
extern FPDF_DOCUMENT FPDF_LoadMemDocument(const void* data_buf, int size, const char* password);
extern void          FPDF_CloseDocument(FPDF_DOCUMENT document);
extern int           FPDF_GetPageCount(FPDF_DOCUMENT document);
extern FPDF_PAGE     FPDF_LoadPage(FPDF_DOCUMENT document, int page_index);
extern void          FPDF_ClosePage(FPDF_PAGE page);
extern double        FPDF_GetPageWidth(FPDF_PAGE page);
extern double        FPDF_GetPageHeight(FPDF_PAGE page);
extern FPDF_BITMAP   FPDFBitmap_Create(int width, int height, int alpha);
extern void          FPDFBitmap_Destroy(FPDF_BITMAP bitmap);
extern void          FPDF_RenderPageBitmap(FPDF_BITMAP bitmap, FPDF_PAGE page,
                       int start_x, int start_y, int size_x, int size_y,
                       int rotate, int flags);
extern void*         FPDFBitmap_GetBuffer(FPDF_BITMAP bitmap);
extern int           FPDFBitmap_GetWidth(FPDF_BITMAP bitmap);
extern int           FPDFBitmap_GetHeight(FPDF_BITMAP bitmap);
extern int           FPDFBitmap_GetStride(FPDF_BITMAP bitmap);

// Outline / bookmark API
extern FPDF_BOOKMARK FPDFBookmark_GetFirstChild(FPDF_DOCUMENT document, FPDF_BOOKMARK bookmark);
extern FPDF_BOOKMARK FPDFBookmark_GetNextSibling(FPDF_DOCUMENT document, FPDF_BOOKMARK bookmark);
extern unsigned long  FPDFBookmark_GetTitle(FPDF_BOOKMARK bookmark, void* buffer, unsigned long buflen);
extern FPDF_DEST      FPDFBookmark_GetDest(FPDF_DOCUMENT document, FPDF_BOOKMARK bookmark);
extern int            FPDFDest_GetDestPageIndex(FPDF_DOCUMENT document, FPDF_DEST dest);

// Page import / document creation / save API
extern FPDF_DOCUMENT FPDF_CreateNewDocument(void);
extern int           FPDF_ImportPagesByIndex(FPDF_DOCUMENT dest_doc,
                                             FPDF_DOCUMENT src_doc,
                                             const int* page_indices,
                                             unsigned long length,
                                             int index);

typedef struct FPDF_FILEWRITE_ {
  int version;
  int (*WriteBlock)(struct FPDF_FILEWRITE_* self,
                    const void* data,
                    unsigned long size);
} FPDF_FILEWRITE;

extern int FPDF_SaveAsCopy(FPDF_DOCUMENT document,
                           FPDF_FILEWRITE* file_write,
                           unsigned long flags);

typedef struct {
    FPDF_FILEWRITE file_write;
    void* buffer;
    size_t size;
    size_t capacity;
} MemBufferWriter;

static int mem_write_block(struct FPDF_FILEWRITE_* self, const void* data, unsigned long size) {
    MemBufferWriter* writer = (MemBufferWriter*)self;
    if (writer->size + size > writer->capacity) {
        size_t new_cap = (writer->capacity == 0) ? 65536 : writer->capacity * 2;
        while (new_cap < writer->size + size) {
            new_cap *= 2;
        }
        void* new_buf = realloc(writer->buffer, new_cap);
        if (!new_buf) {
            return 0;
        }
        writer->buffer = new_buf;
        writer->capacity = new_cap;
    }
    memcpy((char*)writer->buffer + writer->size, data, size);
    writer->size += size;
    return 1;
}

static MemBufferWriter* create_mem_writer(void) {
    MemBufferWriter* writer = (MemBufferWriter*)calloc(1, sizeof(MemBufferWriter));
    if (!writer) return NULL;
    writer->file_write.version = 1;
    writer->file_write.WriteBlock = mem_write_block;
    return writer;
}

static void free_mem_writer(MemBufferWriter* writer) {
    if (writer) {
        if (writer->buffer) free(writer->buffer);
        free(writer);
    }
}
*/
import "C"
import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"sync"
	"unicode/utf16"
	"unsafe"

	pdfsync "ragflow/internal/deepdoc/parser/pdf/pdfsync"
	doctype "ragflow/internal/deepdoc/parser/type"
)

var initOnce sync.Once

// Init initializes the PDFium library. Safe to call multiple times.
func Init() { initOnce.Do(func() { C.FPDF_InitLibrary() }) }

// PageSize returns the post-rotation page dimensions in PDF points.
func PageSize(pdfData []byte, pageIdx int) (float64, float64, error) {
	sizes, _, err := PageSizes(context.Background(), pdfData, []int{pageIdx})
	size := sizes[pageIdx]
	return size[0], size[1], err
}

// PageCount returns the number of pages PDFium reads from the PDF, or 0 when
// PDFium cannot open it or ctx is cancelled. PDFium opens every standard
// security handler, AES-256 included, when the user password is empty.
func PageCount(ctx context.Context, pdfData []byte) int {
	_, count, err := PageSizes(ctx, pdfData, nil)
	if err != nil {
		return 0
	}
	return count
}

// PageSizes reads requested zero-based pages from one open document. Failed
// pages are omitted; valid sizes and the document page count remain available.
func PageSizes(ctx context.Context, pdfData []byte, pageIndexes []int) (sizes map[int][2]float64, count int, err error) {
	lockErr := pdfsync.WithContext(ctx, func() {
		Init()
		data := C.CBytes(pdfData)
		defer C.free(data)
		doc := C.FPDF_LoadMemDocument(data, C.int(len(pdfData)), nil)
		if doc == nil {
			err = fmt.Errorf("pdfium: FPDF_LoadMemDocument returned nil")
			return
		}
		defer C.FPDF_CloseDocument(doc)
		count = int(C.FPDF_GetPageCount(doc))
		sizes = make(map[int][2]float64, len(pageIndexes))
		for _, index := range pageIndexes {
			if cancelErr := ctx.Err(); cancelErr != nil {
				err = errors.Join(err, cancelErr)
				return
			}
			if index < 0 || index >= count {
				err = errors.Join(err, fmt.Errorf("pdfium: page index %d out of range [0,%d)", index, count))
				continue
			}
			if _, ok := sizes[index]; ok {
				continue
			}
			page := C.FPDF_LoadPage(doc, C.int(index))
			if page == nil {
				err = errors.Join(err, fmt.Errorf("pdfium: FPDF_LoadPage(%d) returned nil", index))
				continue
			}
			width, height := float64(C.FPDF_GetPageWidth(page)), float64(C.FPDF_GetPageHeight(page))
			C.FPDF_ClosePage(page)
			if width <= 0 || height <= 0 {
				err = errors.Join(err, fmt.Errorf("pdfium: page %d has invalid dimensions %.1fx%.1f", index, width, height))
				continue
			}
			sizes[index] = [2]float64{width, height}
		}
	})
	if lockErr != nil {
		return nil, 0, lockErr
	}
	return
}

// RenderPage renders a single page of a PDF to an *image.RGBA at the given DPI.
// pdfData is the raw PDF bytes, pageIdx is 0-based.
func RenderPage(pdfData []byte, pageIdx int, dpi float64) (*image.RGBA, error) {
	return RenderPageContext(context.Background(), pdfData, pageIdx, dpi)
}

// RenderPageContext allows cancellation while waiting to render a page.
func RenderPageContext(ctx context.Context, pdfData []byte, pageIdx int, dpi float64) (*image.RGBA, error) {
	return renderBitmap(ctx, pdfData, pageIdx, dpi, nil)
}

// RenderRegion renders only the intersection of r and the rotated page.
// r uses pixels at the requested DPI, with its origin at the displayed top left.
// The returned bitmap starts at (0,0).
func RenderRegion(pdfData []byte, pageIdx int, dpi float64, r image.Rectangle) (*image.RGBA, error) {
	return renderBitmap(context.Background(), pdfData, pageIdx, dpi, &r)
}

func renderBitmap(ctx context.Context, pdfData []byte, pageIdx int, dpi float64, region *image.Rectangle) (out *image.RGBA, err error) {
	lockErr := pdfsync.WithContext(ctx, func() {
		out, err = renderBitmapLocked(pdfData, pageIdx, dpi, region)
	})
	if lockErr != nil {
		return nil, lockErr
	}
	return out, err
}

// renderBitmapLocked requires the PDFium lock for the entire page and bitmap lifetime.
func renderBitmapLocked(pdfData []byte, pageIdx int, dpi float64, region *image.Rectangle) (*image.RGBA, error) {
	Init()
	_, page, pw, ph, closeAll, e := openPage(pdfData, pageIdx)
	if e != nil {
		return nil, e
	}
	defer closeAll()

	scale := dpi / 72.0
	w, h := math.Round(pw*scale), math.Round(ph*scale)
	if !(w >= 1 && h >= 1 && w <= math.MaxInt32 && h <= math.MaxInt32) {
		return nil, fmt.Errorf("pdfium: invalid page %d dimensions at %g DPI", pageIdx, dpi)
	}
	full := image.Rect(0, 0, int(w), int(h))
	clip := full
	if region != nil {
		clip = full.Intersect(*region)
		if clip.Empty() {
			return nil, fmt.Errorf("pdfium: region outside page %d", pageIdx)
		}
	}
	pxW, pxH := clip.Dx(), clip.Dy()

	// Reject absurd pages before pdfium allocates the bitmap. RenderPage
	// holds two buffers at peak: pdfium's pxH*stride bitmap and the
	// image.NewRGBA copy (4 bytes/pixel each), so budget 8 bytes/pixel.
	const maxRenderBytes = 1 << 30
	if pxW > maxRenderBytes/8/pxH {
		return nil, fmt.Errorf("pdfium: page %d render buffers %dx%d exceed %d bytes", pageIdx, pxW, pxH, maxRenderBytes)
	}

	bitmap := C.FPDFBitmap_Create(C.int(pxW), C.int(pxH), 1) // 1 = RGBA
	if bitmap == nil {
		return nil, fmt.Errorf("pdfium: FPDFBitmap_Create(%d,%d) returned nil", pxW, pxH)
	}
	defer C.FPDFBitmap_Destroy(bitmap)

	// Fill with opaque white before rendering, so transparent areas
	// (e.g. outside crop box) are white rather than undefined.
	stride := int(C.FPDFBitmap_GetStride(bitmap))
	buf := C.FPDFBitmap_GetBuffer(bitmap)
	if stride <= 0 || buf == nil {
		return nil, fmt.Errorf("pdfium: bitmap %dx%d has invalid buffer (stride %d)", pxW, pxH, stride)
	}
	// pdfium owns a pxH*stride byte buffer. Describe it directly instead of
	// slicing a fixed [1<<30]byte array, which panicked on large pages.
	pixels := unsafe.Slice((*byte)(buf), pxH*stride)
	for i := range pixels {
		pixels[i] = 255
	}

	// FPDF_ANNOT (0x01) — render annotations.
	// FPDF_LCD_TEXT (0x02) — upgrade text from pdfium's default grayscale
	// anti-aliasing to LCD sub-pixel AA, matching Python pdfplumber's
	// antialiased text more closely. (pdfium anti-aliases by default; 0x02
	// only refines text AA. It does NOT affect vector/figure rendering, which
	// is why dense figure pages keep their ~0.7px raster residual.)
	C.FPDF_RenderPageBitmap(bitmap, page, C.int(-clip.Min.X), C.int(-clip.Min.Y), C.int(full.Dx()), C.int(full.Dy()), 0, 0x01|0x02)

	// pdfium outputs BGRA; convert to RGBA.
	img := image.NewRGBA(image.Rect(0, 0, pxW, pxH))
	for y := 0; y < pxH; y++ {
		for x := 0; x < pxW; x++ {
			off := y*stride + x*4
			img.SetRGBA(x, y, color.RGBA{
				R: pixels[off+2], // B
				G: pixels[off+1], // G
				B: pixels[off],   // R
				A: 255,
			})
		}
	}
	return img, nil
}

// openPage opens a document and page, returning post-rotation dimensions
// and a cleanup function.  Callers must call closeAll() to free resources.
func openPage(pdfData []byte, pageIdx int) (
	doc C.FPDF_DOCUMENT,
	page C.FPDF_PAGE,
	pw, ph float64,
	closeAll func(),
	err error,
) {
	cData := C.CBytes(pdfData)

	doc = C.FPDF_LoadMemDocument(unsafe.Pointer(cData), C.int(len(pdfData)), nil)
	if doc == nil {
		C.free(cData)
		err = fmt.Errorf("pdfium: FPDF_LoadMemDocument returned nil")
		return
	}

	page = C.FPDF_LoadPage(doc, C.int(pageIdx))
	if page == nil {
		C.FPDF_CloseDocument(doc)
		C.free(cData)
		err = fmt.Errorf("pdfium: FPDF_LoadPage(%d) returned nil", pageIdx)
		return
	}

	pw = float64(C.FPDF_GetPageWidth(page))
	ph = float64(C.FPDF_GetPageHeight(page))
	if pw <= 0 || ph <= 0 {
		C.FPDF_ClosePage(page)
		C.FPDF_CloseDocument(doc)
		C.free(cData)
		err = fmt.Errorf("pdfium: invalid page dimensions %.1fx%.1f", pw, ph)
		return
	}

	closeAll = func() {
		C.FPDF_ClosePage(page)
		C.FPDF_CloseDocument(doc)
		C.free(cData)
	}
	return
}

// ExtractOutlines returns the document outline (bookmarks / table of contents)
// from a PDF. Returns nil for empty or broken PDFs. Title decoding uses UTF-16LE
// as required by pdfium's FPDFBookmark_GetTitle.
//
// Traversal is iterative with an explicit stack to avoid stack overflow on deep
// outline trees. pdfium is not thread-safe; all FPDF_* calls are serialized by
// the shared pdfsync.Mu.
func ExtractOutlines(pdfData []byte) []doctype.Outline {
	if len(pdfData) == 0 {
		return nil
	}
	var out []doctype.Outline
	pdfsync.With(func() {
		Init()

		cData := C.CBytes(pdfData)
		defer C.free(cData)

		doc := C.FPDF_LoadMemDocument(unsafe.Pointer(cData), C.int(len(pdfData)), nil)
		if doc == nil {
			return
		}
		defer C.FPDF_CloseDocument(doc)

		type frame struct {
			bm    C.FPDF_BOOKMARK
			level int
		}

		var result []doctype.Outline
		stack := []frame{{bm: C.FPDFBookmark_GetFirstChild(doc, nil), level: 0}}

		for len(stack) > 0 {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if top.bm == nil {
				continue
			}

			// Title (UTF-16LE).
			title := bookmarkTitle(top.bm)

			// Page number.
			pageNum := 1 // default to page 1 if dest is unavailable
			if dest := C.FPDFBookmark_GetDest(doc, top.bm); dest != nil {
				pn := C.FPDFDest_GetDestPageIndex(doc, dest)
				if pn >= 0 {
					pageNum = int(pn) + 1 // pdfium returns 0-based
				}
			}

			result = append(result, doctype.Outline{Title: title, Level: top.level, PageNumber: pageNum})

			// Push siblings after children so children are processed first (pre-order).
			if sibling := C.FPDFBookmark_GetNextSibling(doc, top.bm); sibling != nil {
				stack = append(stack, frame{bm: sibling, level: top.level})
			}
			if child := C.FPDFBookmark_GetFirstChild(doc, top.bm); child != nil {
				stack = append(stack, frame{bm: child, level: top.level + 1})
			}
		}
		out = result
	})
	return out
}

// bookmarkTitle reads a bookmark's title (UTF-16LE) and converts to Go string.
func bookmarkTitle(bm C.FPDF_BOOKMARK) string {
	// First call: get required buffer length in bytes.
	buflen := C.FPDFBookmark_GetTitle(bm, nil, 0)
	if buflen <= 0 {
		return ""
	}
	buf := make([]byte, buflen)
	C.FPDFBookmark_GetTitle(bm, unsafe.Pointer(&buf[0]), buflen)

	// Title is UTF-16LE. Convert to []uint16 then decode.
	n := int(buflen) / 2
	u16 := unsafe.Slice((*uint16)(unsafe.Pointer(&buf[0])), n)

	// Strip trailing null terminator if present.
	if n > 0 && u16[n-1] == 0 {
		u16 = u16[:n-1]
	}
	return string(utf16.Decode(u16))
}

// ExtractPages creates a new PDF document containing only the specified zero-based
// page indices from the source PDF data. The pages are inserted in the order of pageIndices.
func ExtractPages(pdfData []byte, pageIndices []int) ([]byte, error) {
	if len(pdfData) == 0 {
		return nil, errors.New("pdfium: empty pdf data")
	}
	if len(pageIndices) == 0 {
		return nil, errors.New("pdfium: no pages specified")
	}

	var output []byte
	var extractErr error

	pdfsync.With(func() {
		Init()

		cData := C.CBytes(pdfData)
		defer C.free(cData)

		srcDoc := C.FPDF_LoadMemDocument(unsafe.Pointer(cData), C.int(len(pdfData)), nil)
		if srcDoc == nil {
			extractErr = errors.New("pdfium: failed to load source document")
			return
		}
		defer C.FPDF_CloseDocument(srcDoc)

		srcPageCount := int(C.FPDF_GetPageCount(srcDoc))
		cIndices := make([]C.int, len(pageIndices))
		for i, idx := range pageIndices {
			if idx < 0 || idx >= srcPageCount {
				extractErr = fmt.Errorf("pdfium: page index %d out of bounds [0, %d)", idx, srcPageCount)
				return
			}
			cIndices[i] = C.int(idx)
		}

		destDoc := C.FPDF_CreateNewDocument()
		if destDoc == nil {
			extractErr = errors.New("pdfium: failed to create new document")
			return
		}
		defer C.FPDF_CloseDocument(destDoc)

		ok := C.FPDF_ImportPagesByIndex(
			destDoc,
			srcDoc,
			&cIndices[0],
			C.ulong(len(cIndices)),
			0,
		)
		if ok == 0 {
			extractErr = errors.New("pdfium: failed to import pages")
			return
		}

		writer := C.create_mem_writer()
		if writer == nil {
			extractErr = errors.New("pdfium: failed to allocate memory writer")
			return
		}
		defer C.free_mem_writer(writer)

		saved := C.FPDF_SaveAsCopy(destDoc, &writer.file_write, 0)
		if saved == 0 {
			extractErr = errors.New("pdfium: failed to save document copy")
			return
		}

		if writer.size > 0 && writer.buffer != nil {
			output = C.GoBytes(writer.buffer, C.int(writer.size))
		} else {
			extractErr = errors.New("pdfium: exported document is empty")
		}
	})

	return output, extractErr
}

// ExtractPageRange extracts a contiguous range of pages [startPage, endPage] (inclusive, 0-indexed).
func ExtractPageRange(pdfData []byte, startPage, endPage int) ([]byte, error) {
	if startPage < 0 || endPage < startPage {
		return nil, fmt.Errorf("pdfium: invalid page range [%d, %d]", startPage, endPage)
	}
	indices := make([]int, endPage-startPage+1)
	for i := range indices {
		indices[i] = startPage + i
	}
	return ExtractPages(pdfData, indices)
}
