// Copyright 2026 PolitePixels Limited
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// This project stands against fascism, authoritarianism, and all forms of
// oppression. We built this to empower people, not to enable those who would
// strip others of their rights and dignity.

package pdfwriter_domain

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"

	"piko.sh/piko/internal/mem"
)

const (
	// defaultStreamCompressionLevel is the flate level used for PDF streams when no level is
	// set.
	//
	// PDFs are usually made per request, so the default favours speed over the last few
	// percent of file size. Callers who want smaller files can set a higher level through
	// PdfConfig.
	defaultStreamCompressionLevel = zlib.BestSpeed

	// pdfBinaryCommentLine holds the comment line after the PDF header whose high-bit bytes
	// mark the file as binary for transfer tools.
	pdfBinaryCommentLine = "%\xe2\xe3\xcf\xd3\n"
)

var (
	// zlibWriterPools reuses zlib writers across stream objects, with one pool for each
	// flate level, because a writer keeps the level it was created with.
	//
	// A deflate compressor holds large tables that are costly to allocate, and a document
	// writes one compressed stream per object. Reset puts a pooled writer back into the same
	// state as a new one, so the output bytes are the same for a given level.
	zlibWriterPools [zlib.BestCompression + 1]sync.Pool
)

// pdfObject holds the byte offset of a single PDF indirect object.
type pdfObject struct {
	// byteOffset holds the position in the output buffer where this object begins.
	byteOffset int
}

// PdfDocumentWriter builds a complete PDF file in memory.
type PdfDocumentWriter struct {
	// objects holds the byte offset metadata for each allocated object.
	objects []pdfObject

	// buffer holds the accumulated PDF file bytes.
	buffer bytes.Buffer

	// compressionFallbacks counts streams written uncompressed because zlib compression
	// failed. A non-zero count signals an unexpected writer condition worth surfacing.
	compressionFallbacks int

	// compressionLevel is the flate level for stream objects, 1 (fastest) to 9 (smallest).
	// Zero selects defaultStreamCompressionLevel.
	compressionLevel int
}

// AllocateObject reserves an object number and returns it. Object numbers start at 1
// (object 0 is the free-list head in the xref).
//
// Returns int which is the newly allocated object number.
func (writer *PdfDocumentWriter) AllocateObject() int {
	writer.objects = append(writer.objects, pdfObject{})
	return len(writer.objects)
}

// WriteHeader writes the PDF file header including the binary comment that marks this as
// a binary PDF.
func (writer *PdfDocumentWriter) WriteHeader() {
	_, _ = writer.buffer.WriteString("%PDF-1.7\n")
	_, _ = writer.buffer.WriteString(pdfBinaryCommentLine)
}

// WriteObject writes an indirect object with the given number and body content. The byte
// offset is recorded for the xref table.
//
// Takes number (int) which is the object number from AllocateObject.
// Takes body (string) which is the PDF dictionary or value content.
func (writer *PdfDocumentWriter) WriteObject(number int, body string) {
	if number < 1 || number > len(writer.objects) {
		return
	}
	writer.objects[number-1].byteOffset = writer.buffer.Len()
	fmt.Fprintf(&writer.buffer, "%d 0 obj\n%s\nendobj\n", number, body)
}

// WriteStreamObject writes an indirect object whose body is a dictionary followed by a
// zlib-compressed stream.
//
// The /Length key is set automatically. If compression fails, the content is written
// uncompressed as a fallback.
//
// Takes number (int) which is the object number from AllocateObject.
// Takes dictionary (string) which holds additional dictionary entries beyond /Filter and
// /Length.
// Takes streamContent ([]byte) which is the raw bytes to compress and write.
func (writer *PdfDocumentWriter) WriteStreamObject(number int, dictionary string, streamContent []byte) {
	if number < 1 || number > len(writer.objects) {
		return
	}

	level := writer.streamCompressionLevel()
	var compressed bytes.Buffer
	zlibWriter := acquireZlibWriter(&compressed, level)
	zlibError := writeAndCloseZlib(zlibWriter, streamContent)

	if zlibError == nil {
		releaseZlibWriter(zlibWriter, level)
		writer.writeFlateStreamObject(number, dictionary, compressed.Bytes())
		return
	}

	writer.compressionFallbacks++
	writer.objects[number-1].byteOffset = writer.buffer.Len()
	fmt.Fprintf(&writer.buffer, "%d 0 obj\n", number)
	fmt.Fprintf(&writer.buffer, "<< %s /Length %d >>\n", dictionary, len(streamContent))
	_, _ = writer.buffer.WriteString("stream\n")
	_, _ = writer.buffer.Write(streamContent)
	_, _ = writer.buffer.WriteString("\nendstream\nendobj\n")
}

// CompressionFallbackCount returns the number of stream objects written uncompressed
// because zlib compression failed. A non-zero value indicates an unexpected writer
// condition.
//
// Returns int which is the fallback count.
func (writer *PdfDocumentWriter) CompressionFallbackCount() int {
	return writer.compressionFallbacks
}

// WriteRawStreamObject writes an indirect object whose body is a pre-formatted dictionary
// followed by a raw, uncompressed stream.
//
// Unlike WriteStreamObject, the content is not compressed; the caller is responsible for
// any encoding (e.g. DCTDecode for JPEG, or pre-compressed FlateDecode data).
//
// Takes number (int) which is the object number from AllocateObject.
// Takes dictionary (string) which is the complete dictionary string including angle
// brackets.
// Takes streamContent ([]byte) which is the raw bytes to write.
func (writer *PdfDocumentWriter) WriteRawStreamObject(number int, dictionary string, streamContent []byte) {
	if number < 1 || number > len(writer.objects) {
		return
	}
	writer.objects[number-1].byteOffset = writer.buffer.Len()

	fmt.Fprintf(&writer.buffer, "%d 0 obj\n", number)
	fmt.Fprintf(&writer.buffer, "%s\n", dictionary)
	_, _ = writer.buffer.WriteString("stream\n")
	_, _ = writer.buffer.Write(streamContent)
	_, _ = writer.buffer.WriteString("\nendstream\nendobj\n")
}

// WriteTrailer writes the cross-reference table, trailer dictionary, and the startxref
// footer.
//
// Takes catalogueNumber (int) which is the object number of the document catalogue.
// Takes infoNumber (...int) which is the optional object number of the document info
// dictionary; pass 0 to omit it.
func (writer *PdfDocumentWriter) WriteTrailer(catalogueNumber int, infoNumber ...int) {
	crossReferenceOffset := writer.buffer.Len()

	objectCount := len(writer.objects) + 1
	fmt.Fprintf(&writer.buffer, "xref\n0 %d\n", objectCount)

	_, _ = writer.buffer.WriteString("0000000000 65535 f \n")
	for _, object := range writer.objects {
		fmt.Fprintf(&writer.buffer, "%010d 00000 n \n", object.byteOffset)
	}

	_, _ = writer.buffer.WriteString("trailer\n")
	trailer := fmt.Sprintf("<< /Size %d /Root %d 0 R", objectCount, catalogueNumber)
	if len(infoNumber) > 0 && infoNumber[0] > 0 {
		trailer += fmt.Sprintf(" /Info %d 0 R", infoNumber[0])
	}
	trailer += " >>\n"
	_, _ = writer.buffer.WriteString(trailer)
	fmt.Fprintf(&writer.buffer, "startxref\n%d\n%%%%EOF\n", crossReferenceOffset)
}

// Bytes returns the complete PDF file content.
//
// Returns []byte which holds the full PDF file bytes.
func (writer *PdfDocumentWriter) Bytes() []byte {
	return writer.buffer.Bytes()
}

// setCompressionLevel selects the flate level for subsequent stream objects. Values
// outside 1 to 9 (including zero) select defaultStreamCompressionLevel.
//
// Takes level (int) which is the flate level, 1 (fastest) to 9 (smallest).
func (writer *PdfDocumentWriter) setCompressionLevel(level int) {
	writer.compressionLevel = normaliseStreamCompressionLevel(level)
}

// writeFlateStreamObject writes an indirect object whose stream is already
// flate-compressed. The output is the same as WriteStreamObject gives for the same
// compressed bytes, so callers that compress ahead of time stay byte-identical.
//
// Takes number (int) which is the object number from AllocateObject.
// Takes dictionary (string) which holds additional dictionary entries beyond /Filter and
// /Length.
// Takes compressed ([]byte) which is the flate-compressed stream data.
func (writer *PdfDocumentWriter) writeFlateStreamObject(number int, dictionary string, compressed []byte) {
	if number < 1 || number > len(writer.objects) {
		return
	}
	writer.objects[number-1].byteOffset = writer.buffer.Len()

	fmt.Fprintf(&writer.buffer, "%d 0 obj\n", number)
	fmt.Fprintf(&writer.buffer, "<< %s /Filter /FlateDecode /Length %d >>\n", dictionary, len(compressed))
	_, _ = writer.buffer.WriteString("stream\n")
	_, _ = writer.buffer.Write(compressed)
	_, _ = writer.buffer.WriteString("\nendstream\nendobj\n")
}

// streamCompressionLevel returns the effective flate level for this writer.
//
// Returns int which is a valid flate level between 1 and 9.
func (writer *PdfDocumentWriter) streamCompressionLevel() int {
	return normaliseStreamCompressionLevel(writer.compressionLevel)
}

// normaliseStreamCompressionLevel maps out-of-range levels (including the zero value) to
// defaultStreamCompressionLevel.
//
// Takes level (int) which is the requested flate level.
//
// Returns int which is a valid flate level between 1 and 9.
func normaliseStreamCompressionLevel(level int) int {
	if level < zlib.BestSpeed || level > zlib.BestCompression {
		return defaultStreamCompressionLevel
	}
	return level
}

// acquireZlibWriter returns a pooled zlib writer for the given level, reset to write to
// destination. Levels outside 1 to 9 are mapped to defaultStreamCompressionLevel, so the
// pool index is always in range.
//
// Takes destination (io.Writer) which receives the compressed bytes.
// Takes level (int) which is the flate level, 1 (fastest) to 9 (smallest).
//
// Returns *zlib.Writer which is ready for use.
func acquireZlibWriter(destination io.Writer, level int) *zlib.Writer {
	level = normaliseStreamCompressionLevel(level)
	if zlibWriter, ok := zlibWriterPools[level].Get().(*zlib.Writer); ok && zlibWriter != nil {
		zlibWriter.Reset(destination)
		return zlibWriter
	}
	created, err := zlib.NewWriterLevel(destination, level)
	if err != nil {
		return zlib.NewWriter(destination)
	}
	return created
}

// releaseZlibWriter clears the writer's output reference and returns it to its level's
// pool. Callers must only recycle writers whose write and close succeeded.
//
// Takes zlibWriter (*zlib.Writer) which is the writer to recycle; nil is ignored.
// Takes level (int) which is the level the writer was acquired with.
func releaseZlibWriter(zlibWriter *zlib.Writer, level int) {
	if zlibWriter == nil {
		return
	}
	zlibWriter.Reset(io.Discard)
	zlibWriterPools[normaliseStreamCompressionLevel(level)].Put(zlibWriter)
}

// compressPageStreams deflates every page content stream at the same time and returns the
// compressed bytes for each page.
//
// Page streams do not depend on each other and deflate at a fixed level always gives the
// same bytes, so the output matches compressing one page after another; only the
// wall-clock time changes. The number of workers is capped at GOMAXPROCS. A page whose
// compression fails gets a nil entry, and the caller then writes it through the normal
// path.
//
// Takes streams ([]*ContentStream) which holds the painted page content.
// Takes level (int) which is the flate level to compress at.
//
// Returns [][]byte which holds one compressed stream per page, nil on failure.
// Returns error when cancelled during scheduling or compression, or when a worker panics.
func compressPageStreams(ctx context.Context, streams []*ContentStream, level int) ([][]byte, error) {
	compressed := make([][]byte, len(streams))
	workerLimit := min(runtime.GOMAXPROCS(0), len(streams))
	if workerLimit < 1 {
		if err := pageStreamCompressionCancellation(ctx); err != nil {
			return nil, err
		}
		return compressed, nil
	}

	pageErrors := make([]error, len(streams), len(streams)+1)
	semaphore := make(chan struct{}, workerLimit)
	var wg sync.WaitGroup
	var scheduleError error
	for index, stream := range streams {
		if stream == nil {
			continue
		}
		if err := acquireCompressionSlot(ctx, semaphore); err != nil {
			scheduleError = err
			break
		}
		content := mem.Bytes(stream.String())
		wg.Go(func() {
			defer func() { <-semaphore }()
			defer func() { StorePanicAsError(ctx, "page stream compression", recover(), &pageErrors[index]) }()
			compressed[index], pageErrors[index] = compressPageStreamWithContext(ctx, content, level)
		})
	}
	wg.Wait()

	if err := errors.Join(append(pageErrors, scheduleError)...); err != nil {
		return nil, err
	}
	if err := pageStreamCompressionCancellation(ctx); err != nil {
		return nil, err
	}
	return compressed, nil
}

// compressPageStreamWithContext deflates one page stream unless work has been cancelled.
//
// Takes content ([]byte) which is the raw page content.
// Takes level (int) which is the flate level to compress at.
//
// Returns []byte which is the compressed stream, or nil on cancellation or failure.
// Returns error when work was cancelled before compression started.
func compressPageStreamWithContext(ctx context.Context, content []byte, level int) ([]byte, error) {
	if err := pageStreamCompressionCancellation(ctx); err != nil {
		return nil, err
	}
	return compressPageStream(content, level), nil
}

// pageStreamCompressionCancellation returns a wrapped cancellation error when work is
// cancelled.
//
// Returns error wrapping the cancellation cause, or nil when work is still active.
func pageStreamCompressionCancellation(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	return fmt.Errorf("pdfwriter: compressing page streams: %w", context.Cause(ctx))
}

// acquireCompressionSlot waits for a worker semaphore slot while honouring cancellation.
//
// Takes semaphore (chan struct{}) which bounds concurrent page stream compression.
//
// Returns error when cancelled before a slot is acquired.
func acquireCompressionSlot(ctx context.Context, semaphore chan struct{}) error {
	if err := pageStreamCompressionCancellation(ctx); err != nil {
		return err
	}
	select {
	case semaphore <- struct{}{}:
		return nil
	case <-ctx.Done():
		return pageStreamCompressionCancellation(ctx)
	}
}

// compressPageStream deflates one page content stream with a pooled zlib writer.
//
// Takes content ([]byte) which is the raw page content.
// Takes level (int) which is the flate level to compress at.
//
// Returns []byte which is the compressed stream, or nil when compression fails.
func compressPageStream(content []byte, level int) []byte {
	var buffer bytes.Buffer
	zlibWriter := acquireZlibWriter(&buffer, level)
	zlibError := writeAndCloseZlib(zlibWriter, content)
	if zlibError != nil {
		return nil
	}
	releaseZlibWriter(zlibWriter, level)
	return buffer.Bytes()
}

// FormatReference formats an indirect object reference (e.g. "3 0 R").
//
// Takes objectNumber (int) which is the PDF object number.
//
// Returns string which is the formatted reference like "3 0 R".
func FormatReference(objectNumber int) string {
	return fmt.Sprintf("%d 0 R", objectNumber)
}

// FormatArray formats a PDF array (e.g. "[1 2 3]").
//
// Takes items (...string) which are the elements to include in the array.
//
// Returns string which is the formatted array like "[1 2 3]".
func FormatArray(items ...string) string {
	var builder bytes.Buffer
	_ = builder.WriteByte('[')
	for index, item := range items {
		if index > 0 {
			_ = builder.WriteByte(' ')
		}
		_, _ = builder.WriteString(item)
	}
	_ = builder.WriteByte(']')
	return builder.String()
}

// FormatNumber formats a float64 as a PDF number, rendering as an integer if whole or
// with two decimal places otherwise.
//
// Takes value (float64) which is the number to format.
//
// Returns string which is the formatted PDF number.
func FormatNumber(value float64) string {
	return formatFloat(value)
}
