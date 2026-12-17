package request

import (
	"sync"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/gin-gonic/gin"
	"github.com/go-playground/validator/v10"
)

var (
	validate      *validator.Validate
	validatorOnce sync.Once
)

func getValidator() *validator.Validate {
	validatorOnce.Do(func() {
		validate = validator.New()
		// Custom validators are registered here:
		// _ = validate.RegisterValidation("channel_id_hex", channelIdHexValidator)
		// Note: the binding tag validation of gin ShouldBind goes through binding.Validator (a different instance),
		// custom binding validators (such as url_or_empty) are registered in server/http.Create.
	})
	return validate
}

// BodyParse parses and validates a JSON request body.
func BodyParse[R any](c *gin.Context) (req R, err error) {
	// Client input: DEBUG with the reason (field names and rules, no values); the handler logs the 7400 once.
	if err = c.ShouldBind(&req); err != nil {
		log.Debugf("request body parse failed: %v", err)
		return req, xerror.RequestParamsFormatError
	}
	if err = getValidator().Struct(&req); err != nil {
		log.Debugf("request body validation failed: %v", err)
		return req, xerror.RequestParamsValidateError
	}
	return
}

// QueryParser parses and validates the query string.
func QueryParser[R any](c *gin.Context) (req R, err error) {
	if err = c.ShouldBindQuery(&req); err != nil {
		return req, xerror.RequestParamsFormatError
	}
	if err = getValidator().Struct(&req); err != nil {
		return req, xerror.RequestParamsValidateError
	}
	return
}

// UriParser parses and validates path parameters.
func UriParser[R any](c *gin.Context) (req R, err error) {
	if err = c.ShouldBindUri(&req); err != nil {
		return req, xerror.RequestParamsFormatError
	}
	if err = getValidator().Struct(&req); err != nil {
		return req, xerror.RequestParamsValidateError
	}
	return
}

// PathParseByKey is compatible with wallet-style catch-all path parsing (gin's *param carries a leading slash).
func PathParseByKey(c *gin.Context, key string, defaultValue string) string {
	value := c.Param(key)
	if value == "" || value == "/" {
		return defaultValue
	}
	return value[1:] // strip the leading slash
}
