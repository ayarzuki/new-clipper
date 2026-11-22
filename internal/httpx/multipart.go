package httpx

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/textproto"
	"os"
)

type Field struct{ Name, Value string }

type fileBody struct {
	io.Reader
	f *os.File
}

func (b fileBody) Close() error { return b.f.Close() }

// StreamMultipart builds a multipart body that streams the file from disk.
// The fixed parts are rendered up front so the total length is known and the
// request is sent with Content-Length instead of chunked encoding.
func StreamMultipart(fields []Field, fileField, fileName, fileType, path string) (io.ReadCloser, string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", 0, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, "", 0, err
	}
	var head bytes.Buffer
	mw := multipart.NewWriter(&head)
	for _, fl := range fields {
		if err := mw.WriteField(fl.Name, fl.Value); err != nil {
			f.Close()
			return nil, "", 0, err
		}
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, fileField, fileName))
	h.Set("Content-Type", fileType)
	if _, err := mw.CreatePart(h); err != nil {
		f.Close()
		return nil, "", 0, err
	}
	prefix := append([]byte(nil), head.Bytes()...)
	head.Reset()
	mw.Close()
	suffix := append([]byte(nil), head.Bytes()...)
	n := int64(len(prefix)) + st.Size() + int64(len(suffix))
	r := io.MultiReader(bytes.NewReader(prefix), f, bytes.NewReader(suffix))
	return fileBody{Reader: r, f: f}, mw.FormDataContentType(), n, nil
}
