package httpapi

import (
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"insider-campaign/internal/campaign"
	"insider-campaign/internal/content"
	"insider-campaign/internal/segment"
	"insider-campaign/internal/store"
)

// maxCampaignBody leaves room for texts that are too long, so that the marketer
// reads "too long" and not a technical error.
const maxCampaignBody = 128 << 10

// Drafter turns a brief into a saved draft. Tests replace it.
type Drafter interface {
	Create(ctx context.Context, brief string) (campaign.Draft, error)
}

// TextWriter lets the AI write texts and shows them meanwhile. Tests replace it.
type TextWriter interface {
	Write(ctx context.Context, id int64, channels []campaign.Channel, progress campaign.Progress) (campaign.Draft, error)
}

// CampaignStore reads and changes saved campaigns. Tests replace it.
type CampaignStore interface {
	OpenCampaign(ctx context.Context, id int64) (campaign.Draft, store.MeasuredAudience, error)
	SetIgnored(ctx context.Context, id int64, index int32, ignored bool) (campaign.Draft, error)
	SaveTexts(ctx context.Context, id int64, version int32, texts content.Texts) (campaign.Draft, error)
	SetChannels(ctx context.Context, id int64, version int32, channels []campaign.Channel) (campaign.Draft, error)
	SetRule(ctx context.Context, id int64, version int32, rule segment.Rule) (campaign.Draft, error)
	PreviewRule(ctx context.Context, id int64, rule segment.Rule) (store.Audience, error)
	Approve(ctx context.Context, id int64, approval campaign.Approval) (campaign.Draft, store.MeasuredAudience, error)
	Messages(ctx context.Context, id int64, after string) (messages []store.SavedMessage, more bool, err error)
}

// Campaigns is what the campaign routes need.
type Campaigns struct {
	Drafter Drafter
	Writer  TextWriter
	Store   CampaignStore
	Live    Live
	People  PeopleStore
}

type campaignResponse struct {
	ID          int64     `json:"id"`
	Brief       string    `json:"brief"`
	AsOf        time.Time `json:"as_of"`
	Description []string  `json:"description"`
	// Rule is never missing for a saved campaign. An empty rule can't be written,
	// so that it is never read as "everyone".
	Rule segment.Rule `json:"rule,omitzero"`
	// RuleEdited is true once the marketer changed the rule that the AI chose.
	RuleEdited     bool                    `json:"rule_edited"`
	Channels       []campaign.Channel      `json:"channels"`
	ChannelsSource campaign.ChannelsSource `json:"channels_source"`
	Unsupported    []itemResponse          `json:"unsupported"`
	AISource       campaign.Source         `json:"ai_source"`
	// AIFallback and TextsFallback explain why the mock AI took over. They are
	// missing when it didn't, and TextsSource when no AI wrote a text.
	AIFallback    string            `json:"ai_fallback,omitempty"`
	TextsSource   campaign.Source   `json:"texts_source,omitempty"`
	TextsFallback string            `json:"texts_fallback,omitempty"`
	Status        campaign.Status   `json:"status"`
	Version       int               `json:"version"`
	CreatedAt     time.Time         `json:"created_at"`
	Texts         textsResponse     `json:"texts"`
	Problems      []problemResponse `json:"problems"`
}

type textsResponse struct {
	SMS      string        `json:"sms"`
	Email    emailResponse `json:"email"`
	Fallback string        `json:"first_name_fallback"`
}

type emailResponse struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

type problemResponse struct {
	Field   content.Field `json:"field"`
	Message string        `json:"message"`
	Warning bool          `json:"warning"`
}

type unsupportedResponse struct {
	Text        string          `json:"text"`
	Reason      campaign.Reason `json:"reason"`
	Explanation string          `json:"explanation"`
}

type itemResponse struct {
	unsupportedResponse
	Ignored bool `json:"ignored"`
}

type openedCampaign struct {
	campaignResponse
	Audience campaignAudience `json:"audience"`
	Lengths  lengthsResponse  `json:"lengths"`
	Review   *reviewResponse  `json:"review,omitempty"` // Only for a draft.
	// ApprovedAt is missing for a draft.
	ApprovedAt time.Time `json:"approved_at,omitzero"`
}

type reviewResponse struct {
	Fingerprint string     `json:"fingerprint"`
	Messages    recipients `json:"messages"`
	// Confirm is the number to type for a broad audience, else null.
	Confirm  *int           `json:"confirm"`
	Blockers []string       `json:"blockers"`
	Infos    []infoResponse `json:"infos"`
}

type infoResponse struct {
	Message    string `json:"message"`
	CampaignID *int64 `json:"campaign_id"`
}

type lengthsResponse struct {
	SMS      lengthResponse `json:"sms"`
	SMSParts int            `json:"sms_parts"`
	Subject  lengthResponse `json:"subject"`
}

type lengthResponse struct {
	Limit      int    `json:"limit"`
	Recipients int    `json:"recipients"`
	TooLong    int    `json:"too_long"`
	Longest    string `json:"longest"`
}

type campaignAudience struct {
	TotalUsers   int        `json:"total_users"`
	MatchedUsers int        `json:"matched_users"`
	Recipients   recipients `json:"recipients"`
}

type noAudience struct {
	Error       string                `json:"error"`
	Unsupported []unsupportedResponse `json:"unsupported"`
	AIFallback  string                `json:"ai_fallback,omitempty"`
}

func describeUnsupported(u campaign.Unsupported) unsupportedResponse {
	return unsupportedResponse{u.Text, u.Reason, u.Reason.Explain()}
}

func newCampaignResponse(d campaign.Draft) campaignResponse {
	items := make([]itemResponse, len(d.Unsupported))
	for i, item := range d.Unsupported {
		items[i] = itemResponse{describeUnsupported(item.Unsupported), item.Ignored}
	}
	return campaignResponse{
		ID:             d.ID,
		Brief:          d.Brief,
		AsOf:           d.AsOf,
		Description:    d.Rule.Describe(d.AsOf),
		Rule:           d.Rule,
		RuleEdited:     d.RuleEdited,
		Channels:       d.Channels,
		ChannelsSource: d.ChannelsSource,
		Unsupported:    items,
		AISource:       d.Source,
		AIFallback:     d.Fallback.Explain(),
		TextsSource:    d.TextsBy.Source,
		TextsFallback:  d.TextsBy.Fallback.Explain(),
		Status:         d.Status,
		Version:        d.Version,
		CreatedAt:      d.CreatedAt,
		Texts:          textsResponse{d.Texts.SMS, emailResponse(d.Texts.Email), d.Texts.Fallback},
		Problems:       newProblemsResponse(d.Problems()),
	}
}

func newProblemsResponse(found []content.Problem) []problemResponse {
	problems := make([]problemResponse, len(found))
	for i, problem := range found {
		problems[i] = problemResponse(problem)
	}
	return problems
}

func newReviewResponse(r campaign.Review) *reviewResponse {
	response := &reviewResponse{
		Fingerprint: r.Fingerprint,
		Messages:    recipients{SMS: r.SMS, Email: r.Email},
		Blockers:    append([]string{}, r.Blockers...),
		Infos:       make([]infoResponse, len(r.Infos)),
	}
	if messages := r.Messages(); r.Broad && messages > 0 {
		response.Confirm = &messages
	}
	for i, info := range r.Infos {
		response.Infos[i].Message = info.Message
		if info.CampaignID != 0 {
			response.Infos[i].CampaignID = &info.CampaignID
		}
	}
	return response
}

func handleCreateCampaign(drafter Drafter) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Brief string `json:"brief"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		draft, err := drafter.Create(r.Context(), input.Brief)
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, newCampaignResponse(draft))
	}
}

func handleOpenCampaign(campaigns CampaignStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeCampaignError(w, r, campaign.ErrNotFound)
			return
		}
		draft, audience, err := campaigns.OpenCampaign(r.Context(), id)
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, newOpenedCampaign(draft, audience))
	}
}

func newOpenedCampaign(draft campaign.Draft, audience store.MeasuredAudience) openedCampaign {
	opened := openedCampaign{
		campaignResponse: newCampaignResponse(draft),
		Audience: campaignAudience{
			TotalUsers:   audience.TotalUsers,
			MatchedUsers: audience.MatchedUsers,
			Recipients:   recipients{SMS: audience.SMS, Email: audience.Email},
		},
		Lengths: lengthsResponse{
			SMS:      lengthResponse(audience.SMSLength),
			SMSParts: audience.SMSParts,
			Subject:  lengthResponse(audience.SubjectLength),
		},
		ApprovedAt: audience.ApprovedAt,
	}
	if audience.Review != nil {
		opened.Review = newReviewResponse(*audience.Review)
		// The review knows who gets which text, so a text that nobody gets has no problems.
		opened.Problems = newProblemsResponse(audience.Review.Problems)
	}
	return opened
}

func handleSaveTexts(campaigns CampaignStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeCampaignError(w, r, campaign.ErrNotFound)
			return
		}
		// A missing text must not count as an emptied one.
		var input struct {
			Version int32 `json:"version"`
			Texts   struct {
				SMS   *string `json:"sms"`
				Email struct {
					Subject *string `json:"subject"`
					Body    *string `json:"body"`
				} `json:"email"`
				Fallback *string `json:"first_name_fallback"`
			} `json:"texts"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		texts := input.Texts
		if input.Version < 1 || texts.SMS == nil || texts.Email.Subject == nil || texts.Email.Body == nil || texts.Fallback == nil {
			writeError(w, http.StatusBadRequest, "the request is not valid")
			return
		}
		draft, err := campaigns.SaveTexts(r.Context(), id, input.Version, content.Texts{
			SMS:      *texts.SMS,
			Email:    content.Email{Subject: *texts.Email.Subject, Body: *texts.Email.Body},
			Fallback: *texts.Fallback,
		})
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, newCampaignResponse(draft))
	}
}

func handleSetChannels(campaigns CampaignStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeCampaignError(w, r, campaign.ErrNotFound)
			return
		}
		var input struct {
			Version  int32              `json:"version"`
			Channels []campaign.Channel `json:"channels"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		if input.Version < 1 || input.Channels == nil {
			writeError(w, http.StatusBadRequest, "the request is not valid")
			return
		}
		draft, err := campaigns.SetChannels(r.Context(), id, input.Version, input.Channels)
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, newCampaignResponse(draft))
	}
}

func handleSetIgnored(campaigns CampaignStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, idErr := strconv.ParseInt(r.PathValue("id"), 10, 64)
		index, indexErr := strconv.ParseInt(r.PathValue("index"), 10, 32)
		if idErr != nil || indexErr != nil {
			writeCampaignError(w, r, campaign.ErrNotFound)
			return
		}
		var input struct {
			// A missing value must not count as a choice.
			Ignored *bool `json:"ignored"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		if input.Ignored == nil {
			writeError(w, http.StatusBadRequest, "the request is not valid")
			return
		}
		draft, err := campaigns.SetIgnored(r.Context(), id, int32(index), *input.Ignored)
		if err != nil {
			writeCampaignError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, newCampaignResponse(draft))
	}
}

// readJSON answers the request itself when it returns false.
func readJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	body, err := readBody(w, r, maxCampaignBody)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeError(w, http.StatusRequestEntityTooLarge, "the request is too large")
			return false
		}
		writeError(w, http.StatusBadRequest, "could not read the request")
		return false
	}
	if err := jsonv2.Unmarshal(body, into, jsonv2.RejectUnknownMembers(true)); err != nil {
		writeError(w, http.StatusBadRequest, "the request is not valid")
		return false
	}
	return true
}

func writeCampaignError(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		return // The browser gave up, so nobody reads the answer.
	}
	if none, ok := errors.AsType[*campaign.NoAudienceError](err); ok {
		unsupported := make([]unsupportedResponse, len(none.Unsupported))
		for i, u := range none.Unsupported {
			unsupported[i] = describeUnsupported(u)
		}
		writeJSON(w, http.StatusUnprocessableEntity, noAudience{none.Error(), unsupported, none.Fallback.Explain()})
		return
	}
	if blocked, ok := errors.AsType[*campaign.BlockedError](err); ok {
		writeJSON(w, http.StatusUnprocessableEntity, blockedResponse{errorResponse{blocked.Error(), "blocked"}, blocked.Blockers})
		return
	}
	if limited, ok := errors.AsType[*campaign.LimitError](err); ok {
		// Rounded up, because retrying a moment too early fails again.
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(limited.RetryAfter.Seconds()))))
		writeError(w, http.StatusTooManyRequests, "the AI is busy right now, try again shortly")
		return
	}
	status, code, message := explainCampaignError(r, err)
	writeJSON(w, status, errorResponse{message, code})
}

// errorResponse has a code when the page must act on the reason, because all
// conflicts have the same status.
type errorResponse struct {
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
}

// clientErrors are caused by the request, so they are explained and not logged.
var clientErrors = []struct {
	err    error
	status int
	code   string
}{
	{campaign.ErrEmptyBrief, http.StatusUnprocessableEntity, ""},
	{campaign.ErrBriefTooLong, http.StatusUnprocessableEntity, ""},
	{campaign.ErrInvalidChannels, http.StatusUnprocessableEntity, ""},
	{content.ErrTextTooLong, http.StatusUnprocessableEntity, ""},
	{campaign.ErrNotFound, http.StatusNotFound, ""},
	{store.ErrNoPerson, http.StatusNotFound, ""},
	{campaign.ErrChanged, http.StatusConflict, "changed"},
	{campaign.ErrApproved, http.StatusConflict, "approved"},
	{campaign.ErrReviewChanged, http.StatusConflict, "review_changed"},
	{campaign.ErrNotApproved, http.StatusConflict, "not_approved"},
	{campaign.ErrNotConfirmed, http.StatusUnprocessableEntity, "confirm"},
	{campaign.ErrWritten, http.StatusConflict, "written"},
	{campaign.ErrWriting, http.StatusConflict, "writing"},
}

// explainCampaignError returns what to tell the marketer, and logs the errors
// that are ours.
func explainCampaignError(r *http.Request, err error) (status int, code, message string) {
	for _, client := range clientErrors {
		if errors.Is(err, client.err) {
			return client.status, client.code, client.err.Error()
		}
	}
	slog.Error("campaign request", "method", r.Method, "path", r.URL.Path, "error", err)
	switch {
	case errors.Is(err, campaign.ErrRefused) && errors.Is(err, campaign.ErrWriteFailed):
		return http.StatusBadGateway, "refused", "the AI refused to write about this brief, write the texts yourself or edit the brief"
	case errors.Is(err, campaign.ErrRefused):
		return http.StatusBadGateway, "refused", "the AI refused this brief, change it and try again"
	// Checked before the timeouts, because the AI can also run out of time.
	case errors.Is(err, campaign.ErrAIFailed):
		return http.StatusBadGateway, "", "the AI could not read the brief, try again"
	case errors.Is(err, campaign.ErrWriteFailed):
		return http.StatusBadGateway, "", "the AI could not write the texts, try again"
	case errors.Is(err, campaign.ErrUnusable):
		return http.StatusInternalServerError, "", "this draft can no longer be used, create a new one from the brief"
	case errors.Is(err, store.ErrTooSlow), errors.Is(err, context.DeadlineExceeded):
		return http.StatusServiceUnavailable, "", "the database took too long, try again"
	}
	return http.StatusInternalServerError, "", "something went wrong, try again"
}
