//go:build !windows

package pc

import (
	"context"
	"errors"
)

func wpnDBSignature() string { return "" }

func lookupAppDisplayName(_ string) string { return "" }

func queryWindowsToasts() ([]winToastRow, error) {
	return nil, errors.New("unsupported OS")
}

func activateWindowsToast(_ context.Context, _ activateReq) (string, error) {
	return "", errors.New("unsupported OS")
}

func sendTestWindowsToast(_ context.Context, _, _, _ string) error {
	return errors.New("unsupported OS")
}

func getQuietHoursProfile() (string, error) {
	return "", errors.New("unsupported OS")
}

func setQuietHoursProfile(_ string) error {
	return errors.New("unsupported OS")
}
