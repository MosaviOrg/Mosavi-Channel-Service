package response

import (
	"errors"
	"net/http"
	"strings"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	gci18n "github.com/MosaviOrg/Mosavi-Go-Common/i18n"
	"github.com/gin-gonic/gin"
)

// localizer is the go-common i18n client: the single point where the error Msg is rendered in the user's language.
// When nil (not injected: cron / tests / BaseUrl not configured), Error uses the static Msg directly, same as the behaviour before integration.
var localizer *gci18n.Client

// SetLocalizer injects the i18n client (called in the OnStart phase of infra.RegisterI18nRuntime).
func SetLocalizer(c *gci18n.Client) { localizer = c }

// Success is the success response
func Success[T any](c *gin.Context, data T) {
	r := res.Result[T]{}
	r.Msg = xerror.Success.Msg
	r.Code = xerror.Success.Code
	r.Data = data
	c.JSON(http.StatusOK, r)
}

// Error is the error response (uniformly absorbs business *xerror.Error; anything else degrades to InternalServerError).
// Msg is rendered through i18n in the user's language; on an entry miss / when the localizer is not injected it falls back to the static Msg.
func Error(c *gin.Context, err error) {
	r := res.Result[any]{}
	var e *xerror.Error
	if !errors.As(err, &e) {
		e = xerror.InternalServerError
	}
	r.Msg = localizeMsg(c, e)
	r.Code = e.Code
	r.Data = map[string]any{}
	c.JSON(http.StatusOK, r)
}

// localizeMsg renders the error Msg in the language of the UserAgent; when it cannot be localized, the static Msg is returned as is.
//
// Principle "server msg = final display text": entry placeholders are filled in by I18nArgs and the literal `\n` is normalized to a
// real newline; if placeholders remain in the rendered result (entry and arguments mismatch), it falls back to the static Msg, so that no half-finished text goes out.
func localizeMsg(c *gin.Context, e *xerror.Error) string {
	key := e.I18nKey()
	if localizer == nil || key == "" {
		return e.Msg
	}
	rendered := localizer.TOr(apicontext.NewApiContext(c), key, "", e.I18nArgs()...)
	if rendered == "" { // entry miss (snapshot lacks the key / empty snapshot) -> fall back to the static Msg
		return e.Msg
	}
	if strings.Contains(rendered, "%s") || strings.Contains(rendered, "%@") || strings.Contains(rendered, "%!") {
		return e.Msg
	}
	return strings.ReplaceAll(rendered, `\n`, "\n")
}

// SelectSuccess is the paginated response (with total)
func SelectSuccess[T any](c *gin.Context, data T, count int) {
	r := res.PageResult[T]{}
	r.Msg = xerror.Success.Msg
	r.Code = xerror.Success.Code
	r.Data = data
	r.Total = count
	c.JSON(http.StatusOK, r)
}
