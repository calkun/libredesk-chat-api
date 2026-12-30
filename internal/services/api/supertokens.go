package api

import (
	"net/http"

	"github.com/supertokens/supertokens-golang/recipe/emailpassword"
	"github.com/supertokens/supertokens-golang/recipe/session"
	"github.com/supertokens/supertokens-golang/recipe/session/sessmodels"
	"github.com/supertokens/supertokens-golang/supertokens"
)

// superTokensConfig enables password logins and header-based sessions.
// SuperTokens' own routes are never mounted, because its middleware is not
// used: they would create logins without a users row.
func superTokensConfig(connectionURI string) supertokens.TypeInput {
	return supertokens.TypeInput{
		Supertokens: &supertokens.ConnectionInfo{ConnectionURI: connectionURI},
		AppInfo: supertokens.AppInfo{
			AppName: "Libredesk Chat",
			// Required by the SDK and only used as the token issuer.
			APIDomain:     "http://localhost:8071",
			WebsiteDomain: "http://localhost:8071",
		},
		RecipeList: []supertokens.Recipe{
			emailpassword.Init(nil),
			session.Init(&sessmodels.TypeInput{
				GetTokenTransferMethod: func(*http.Request, bool, supertokens.UserContext) sessmodels.TokenTransferMethod {
					return sessmodels.HeaderTransferMethod
				},
			}),
		},
	}
}
