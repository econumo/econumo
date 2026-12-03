package apiparity

import (
	"bytes"
	"mime/multipart"
)

func init() {
	// The harness has no AI provider, so an upload answers "unavailable"
	// without its body being read, even one with no file part; a readonly
	// caller is stopped by the write gate before the handler.
	register(Scenario{Name: "transaction_read_statement", Calls: func() []Call {
		const path = "/api/v1/transaction/read-statement"
		pdf, pdfType := statementBody("file", "statement.pdf", []byte("%PDF-1.4\n%%EOF\n"))
		other, otherType := statementBody("other", "statement.pdf", []byte("%PDF-1.4\n%%EOF\n"))
		return []Call{
			{Label: "err:read-statement-unavailable", Method: "POST", Path: path, Auth: "owner", RawBody: pdf, ContentType: pdfType},
			{Label: "err:read-statement-readonly", Method: "POST", Path: path, Auth: "readonly", RawBody: pdf, ContentType: pdfType},
			{Label: "err:read-statement-missing-file-unavailable", Method: "POST", Path: path, Auth: "owner", RawBody: other, ContentType: otherType},
		}
	}})
}

func statementBody(field, name string, data []byte) ([]byte, string) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile(field, name)
	if err != nil {
		panic(err)
	}
	if _, err := fw.Write(data); err != nil {
		panic(err)
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes(), w.FormDataContentType()
}
