package api

import (
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"time"

	"github.com/econumo/econumo/internal/model"
	apptransaction "github.com/econumo/econumo/internal/transaction"
	"github.com/econumo/econumo/internal/web/httpx"
	"github.com/econumo/econumo/internal/web/middleware"
)

// The provider call can take over a minute: the server's own write timeout
// would cut the reply, so the handler sets its own deadlines.
var (
	readStatementUploadWindow = 60 * time.Second
	readStatementReplyWindow  = 100 * time.Second
)

// ReadStatement handles POST /api/v1/transaction/read-statement (auth,
// multipart/form-data, field file). Returns the JSON envelope with data =
// {rows, currency, complete}.
//
// @Summary     Read a bank statement file into transaction rows with AI
// @Description Sends the WHOLE uploaded file (PDF, image or text) to the server's AI provider, only at the caller's explicit request, and returns the rows it read as data = {rows: [[date, description, amount]], currency, complete}. Nothing of the file is stored. Unavailable when AI is off or the caller opted out of AI.
// @Tags        Transaction
// @Accept      multipart/form-data
// @Produce     json
// @Param       file formData file true "Statement file (PDF, JPEG, PNG, WebP or text), up to 10 MiB"
// @Success     200 {object} apidoc.JsonResponseOk{data=model.ReadStatementResult}
// @Failure     400 {object} apidoc.JsonResponseError
// @Failure     401 {object} apidoc.JsonResponseUnauthorized
// @Failure     402 {object} apidoc.JsonResponseError
// @Failure     429 {object} apidoc.JsonResponseError
// @Failure     500 {object} apidoc.JsonResponseException
// @Security    Bearer
// @Router      /api/v1/transaction/read-statement [post]
func (h *Handlers) ReadStatement(w http.ResponseWriter, r *http.Request) {
	userID, ok := middleware.RequireUser(w, r)
	if !ok {
		return
	}
	if err := h.svc.CheckStatementAccess(r.Context(), userID); err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}

	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(readStatementUploadWindow))
	_ = rc.SetWriteDeadline(time.Now().Add(readStatementUploadWindow + 5*time.Second))
	r.Body = http.MaxBytesReader(w, r.Body, maxImportRequest)
	data, err := readStatementFile(r)
	if err != nil {
		if errors.Is(err, errStatementNotAFile) {
			err = apptransaction.StatementUnsupportedError()
		} else {
			err = apptransaction.StatementUnreadableError()
		}
		httpx.WriteError(r.Context(), w, err)
		return
	}
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Now().Add(readStatementReplyWindow))

	res, err := h.svc.ReadStatement(r.Context(), userID, model.ReadStatementRequest{Data: data})
	if err != nil {
		httpx.WriteError(r.Context(), w, err)
		return
	}
	httpx.OK(w, res)
}

// errStatementNotAFile is what the caller sent: no file part, not multipart,
// or a file over the cap. Any other failure is the transfer's own (a broken
// connection, the upload deadline, a body over the request cap).
var errStatementNotAFile = errors.New("statement file")

func readStatementFile(r *http.Request) ([]byte, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, errStatementNotAFile
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return nil, errStatementNotAFile
		}
		if err != nil {
			return nil, err
		}
		if part.FormName() != "file" {
			continue
		}
		data, err := readStatementPart(part)
		if err != nil {
			return nil, err
		}
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			return nil, err
		}
		return data, nil
	}
}

func readStatementPart(part *multipart.Part) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(part, maxImportUpload+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxImportUpload {
		return nil, errStatementNotAFile
	}
	return data, nil
}
