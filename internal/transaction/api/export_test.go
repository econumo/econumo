package api

import "time"

func SetReadStatementWindows(upload, reply time.Duration) (restore func()) {
	u, r := readStatementUploadWindow, readStatementReplyWindow
	readStatementUploadWindow, readStatementReplyWindow = upload, reply
	return func() { readStatementUploadWindow, readStatementReplyWindow = u, r }
}
