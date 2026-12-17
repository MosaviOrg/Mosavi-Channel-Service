package middlewares

import (
	"github.com/gin-gonic/gin"
)

// BusinessValidate is the business parameter validation middleware (Pubkey required, etc.).
//
// TODO(Step 7): after the go-common integration + xerror extension (NewMissingPubkeyError)
// are done, implement it following Mosavi-Group-Service/internal/server/http/middlewares/business_validate.go;
// for now it is a placeholder to align with the Group directory structure.
func BusinessValidate() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		ctx.Next()
	}
}
