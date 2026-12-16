package settings

import (
	"context"
	"encoding/json"
	"fmt"

	"go.laravel.com/crypt"
)

// encode returns the payload column of value, a setting's value: its JSON,
// or, for an encrypted setting, the JSON string of the value's JSON
// encrypted with the application's APP_KEY.
func encode(ctx context.Context, f field, value any) (string, error) {
	if !f.encrypted {
		payload, err := json.Marshal(value)
		if err != nil {
			return "", fmt.Errorf("settings: the setting %s doesn't encode as JSON: %w", f.name, err)
		}

		return string(payload), nil
	}

	encrypter, err := encrypterOf(ctx)
	if err != nil {
		return "", err
	}
	ciphertext, err := encrypter.Encrypt(value)
	if err != nil {
		return "", fmt.Errorf("settings: the setting %s can't be encrypted: %w", f.name, err)
	}
	payload, err := json.Marshal(ciphertext)
	if err != nil {
		return "", err
	}

	return string(payload), nil
}

// decode decodes payload, a setting's payload column, into dst, a pointer
// to the setting's field.
func decode(ctx context.Context, group string, f field, payload string, dst any) error {
	plaintext := []byte(payload)
	if f.encrypted {
		var ciphertext string
		if err := json.Unmarshal(plaintext, &ciphertext); err != nil {
			return fmt.Errorf("settings: the setting %s.%s is encrypted, but its stored value isn't a string of ciphertext: save it again", group, f.name)
		}
		encrypter, err := encrypterOf(ctx)
		if err != nil {
			return err
		}
		decrypted, err := encrypter.DecryptString(ciphertext)
		if err != nil {
			return fmt.Errorf("settings: the setting %s.%s can't be decrypted with APP_KEY or APP_PREVIOUS_KEYS: %w", group, f.name, err)
		}
		plaintext = []byte(decrypted)
	}
	if err := json.Unmarshal(plaintext, dst); err != nil {
		return fmt.Errorf("settings: the stored value of %s.%s isn't the JSON of a %s: %w", group, f.name, f.typ, err)
	}

	return nil
}

// encrypterOf returns the application's encrypter. Contexts without an
// application, like the one laraveltest.RefreshDatabase runs migrations
// with, get an error rather than a panic.
func encrypterOf(ctx context.Context) (encrypter *crypt.Encrypter, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("settings: encrypted settings need the application's APP_KEY, which this context doesn't carry: %v", recovered)
		}
	}()

	return crypt.From(ctx)
}
