package service

import (
	"errors"
	"fmt"

	"github.com/supertokens/supertokens-golang/recipe/emailpassword"
	"github.com/supertokens/supertokens-golang/supertokens"
)

func validatePasswordWithSuperTokens(password string) error {
	recipe := emailpassword.GetRecipeInstance()
	if recipe == nil {
		return errors.New("emailpassword recipe is not initialized")
	}

	for _, field := range recipe.Config.SignUpFeature.FormFields {
		if field.ID != "password" {
			continue
		}
		if field.Validate == nil {
			return errors.New("emailpassword password validator is not configured")
		}
		if failureReason := field.Validate(password, supertokens.DefaultTenantId); failureReason != nil {
			return fmt.Errorf("%w: %s", ErrPasswordPolicyViolated, *failureReason)
		}
		return nil
	}

	return errors.New("emailpassword password validator is not configured")
}
