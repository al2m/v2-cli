//go:build windows

package core

func validateAppBinary(data []byte) error {
	return validateBinaryForOS("windows", data)
}
