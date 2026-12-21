package protocol

import (
	"context"
	"net/url"
	"strings"
	"time"
)

// Google Workspace RPC and push event message types.
const (
	MsgGoogleWorkStatusReq         = "googlework.status.request"
	MsgGoogleWorkStatusResp        = "googlework.status.response"
	MsgGoogleWorkImportClientReq   = "googlework.import_client.request"
	MsgGoogleWorkImportClientResp  = "googlework.import_client.response"
	MsgGoogleWorkConnectStartReq   = "googlework.connect_start.request"
	MsgGoogleWorkConnectStartResp  = "googlework.connect_start.response"
	MsgGoogleWorkConnectCancelReq  = "googlework.connect_cancel.request"
	MsgGoogleWorkConnectCancelResp = "googlework.connect_cancel.response"
	MsgGoogleWorkDisconnectReq     = "googlework.disconnect.request"
	MsgGoogleWorkDisconnectResp    = "googlework.disconnect.response"
	MsgGoogleWorkRecentReq         = "googlework.recent.request"
	MsgGoogleWorkRecentResp        = "googlework.recent.response"
	MsgGoogleWorkCreateReq         = "googlework.create.request"
	MsgGoogleWorkCreateResp        = "googlework.create.response"
	MsgGoogleWorkMailDraftReq      = "googlework.mail_draft.request"
	MsgGoogleWorkMailDraftResp     = "googlework.mail_draft.response"
	MsgGoogleWorkMailReviewReq     = "googlework.mail_review.request"
	MsgGoogleWorkMailReviewResp    = "googlework.mail_review.response"
	MsgGoogleWorkMailSendReq       = "googlework.mail_send.request"
	MsgGoogleWorkMailSendResp      = "googlework.mail_send.response"
	MsgGoogleWorkConnectDoneEvent  = "googlework.connect_done"
)

// Structured Google Workspace RPC error codes (maps 401/403 and domain errors so UI never imports googleapi).
const (
	GoogleWorkErrStorage   = "googlework_storage"
	GoogleWorkErrClient    = "googlework_invalid_client"
	GoogleWorkErrInput     = "googlework_invalid_input"
	GoogleWorkErrChanged   = "googlework_draft_changed"
	GoogleWorkErrAuth      = "googlework_auth"
	GoogleWorkErrForbidden = "googlework_forbidden"
	GoogleWorkErrCanceled  = "googlework_canceled"
	GoogleWorkErrFailed    = "googlework_failed"
)

// IsGoogleWorkErrorCode reports whether code belongs to a typed GoogleWorkError.
func IsGoogleWorkErrorCode(code string) bool {
	return strings.HasPrefix(code, "googlework_")
}

// GoogleWorkError carries a structured error code from the daemon's Google Workspace service.
type GoogleWorkError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *GoogleWorkError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	return e.Code
}

func (e *GoogleWorkError) Is(target error) bool {
	if e == nil {
		return false
	}
	if target == context.Canceled {
		return e.Code == GoogleWorkErrCanceled
	}
	return false
}

// GoogleWorkProduct names a Google Workspace surface supported by Studio.
type GoogleWorkProduct string

const (
	GoogleWorkDrive    GoogleWorkProduct = "Drive"
	GoogleWorkDocs     GoogleWorkProduct = "Docs"
	GoogleWorkSheets   GoogleWorkProduct = "Sheets"
	GoogleWorkSlides   GoogleWorkProduct = "Slides"
	GoogleWorkGmail    GoogleWorkProduct = "Gmail"
	GoogleWorkCalendar GoogleWorkProduct = "Calendar"
	GoogleWorkMeet     GoogleWorkProduct = "Meet"
)

// GoogleWorkAccess selects which Google Workspace scope groups are requested/granted.
type GoogleWorkAccess struct {
	Files  bool `json:"files,omitempty"`
	Mail   bool `json:"mail,omitempty"`
	Events bool `json:"events,omitempty"`
}

// Allows reports whether this access set authorizes operations on product p.
func (a GoogleWorkAccess) Allows(p GoogleWorkProduct) bool {
	switch p {
	case GoogleWorkGmail:
		return a.Mail
	case GoogleWorkCalendar, GoogleWorkMeet:
		return a.Events
	case GoogleWorkDrive, GoogleWorkDocs, GoogleWorkSheets, GoogleWorkSlides:
		return a.Files
	}
	return false
}

// SafeGoogleLink reports whether raw is an HTTPS URL pointing to a known Google Workspace host.
func SafeGoogleLink(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	switch u.Host {
	case "drive.google.com", "docs.google.com", "mail.google.com", "calendar.google.com", "www.google.com", "meet.google.com", "slides.google.com", "sheets.google.com":
		return true
	}
	return false
}

// GoogleWorkStatusResponse reports the current Google Workspace connection state on the daemon.
type GoogleWorkStatusResponse struct {
	Connected bool             `json:"connected"`
	Email     string           `json:"email,omitempty"`
	Access    GoogleWorkAccess `json:"access"`
	ClientID  string           `json:"clientId,omitempty"`
}

// GoogleWorkImportClientRequest uploads a desktop OAuth client JSON file to the daemon.
type GoogleWorkImportClientRequest struct {
	RawJSON []byte `json:"rawJson"`
}

// GoogleWorkImportClientResponse returns the validated OAuth desktop client ID (never the secret).
type GoogleWorkImportClientResponse struct {
	ClientID string `json:"clientId"`
}

// GoogleWorkConnectStartRequest begins a loopback OAuth flow on the daemon.
type GoogleWorkConnectStartRequest struct {
	Access GoogleWorkAccess `json:"access"`
}

// GoogleWorkConnectStartResponse returns the browser authorization URL and flow ID.
type GoogleWorkConnectStartResponse struct {
	FlowID  string `json:"flowId"`
	AuthURL string `json:"authUrl"`
}

// GoogleWorkConnectCancelRequest cancels an in-flight OAuth flow.
type GoogleWorkConnectCancelRequest struct {
	FlowID string `json:"flowId,omitempty"`
}

// GoogleWorkConnectCancelResponse reports whether an active OAuth flow was canceled.
type GoogleWorkConnectCancelResponse struct {
	Canceled bool `json:"canceled"`
}

// GoogleWorkDisconnectResponse reports that stored Google Workspace credentials were removed.
type GoogleWorkDisconnectResponse struct {
	Disconnected bool `json:"disconnected"`
}

// GoogleWorkItem is one Drive file, Gmail thread, Calendar event, or Meet link.
type GoogleWorkItem struct {
	Title  string `json:"title,omitempty"`
	Detail string `json:"detail,omitempty"`
	URL    string `json:"url,omitempty"`
}

// GoogleWorkRecentRequest lists recent items for a product.
type GoogleWorkRecentRequest struct {
	Product GoogleWorkProduct `json:"product"`
}

// GoogleWorkRecentResponse returns recent items for a product.
type GoogleWorkRecentResponse struct {
	Items []GoogleWorkItem `json:"items"`
}

// GoogleWorkCreateRequest creates a new Google Workspace resource (folder, doc, sheet, slide, event, or meet).
type GoogleWorkCreateRequest struct {
	Product     GoogleWorkProduct `json:"product"`
	Title       string            `json:"title"`
	Start       time.Time         `json:"start,omitzero"`
	DurationSec int64             `json:"durationSec,omitempty"`
}

// GoogleWorkCreateResponse returns the created item.
type GoogleWorkCreateResponse struct {
	Item GoogleWorkItem `json:"item"`
}

// GoogleWorkDraft represents a reviewed Gmail draft tied to a specific Gmail draft ID, message revision, and account.
type GoogleWorkDraft struct {
	ID      string `json:"id,omitempty"`
	Version string `json:"version,omitempty"`
	Account string `json:"account,omitempty"`
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// GoogleWorkMailDraftRequest creates a Gmail draft.
type GoogleWorkMailDraftRequest struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// GoogleWorkMailDraftResponse returns the persisted Gmail draft metadata.
type GoogleWorkMailDraftResponse struct {
	Draft GoogleWorkDraft `json:"draft"`
}

// GoogleWorkMailReviewRequest verifies that a Gmail draft has not changed since creation.
type GoogleWorkMailReviewRequest struct {
	Draft GoogleWorkDraft `json:"draft"`
}

// GoogleWorkMailReviewResponse confirms the draft matches its saved version.
type GoogleWorkMailReviewResponse struct {
	OK bool `json:"ok"`
}

// GoogleWorkMailSendRequest sends a previously reviewed Gmail draft.
type GoogleWorkMailSendRequest struct {
	Draft GoogleWorkDraft `json:"draft"`
}

// GoogleWorkMailSendResponse reports that the draft was sent.
type GoogleWorkMailSendResponse struct {
	Sent bool `json:"sent"`
}

// GoogleWorkConnectDoneEvent is pushed when an OAuth flow started by connect_start completes or fails.
type GoogleWorkConnectDoneEvent struct {
	FlowID    string           `json:"flowId"`
	OK        bool             `json:"ok"`
	Email     string           `json:"email,omitempty"`
	Access    GoogleWorkAccess `json:"access"`
	ErrorCode string           `json:"errorCode,omitempty"`
	Error     string           `json:"error,omitempty"`
}
