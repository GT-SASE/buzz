package lib

import "io"

// Reads a request body up to a limit, keeping the exact bytes. The body comes
// from an unauthenticated caller, so nothing here trusts the declared length.

// IsDeclaredLengthWithin checks a Content-Length header value against a limit.
// A missing length is allowed, because ReadBodyWithin enforces the limit anyway.
func IsDeclaredLengthWithin(contentLength string, present bool, limit int64) bool {
	if !present {
		return true
	}
	if len(contentLength) < 1 || len(contentLength) > 15 {
		return false
	}
	var length int64
	for i := range len(contentLength) {
		digit := contentLength[i]
		if digit < '0' || digit > '9' {
			return false
		}
		length = length*10 + int64(digit-'0')
	}
	return length <= limit
}

// ReadBodyWithin reads at most limit bytes and says false as soon as the body
// passes the limit, without reading the rest.
func ReadBodyWithin(body io.Reader, limit int64) ([]byte, bool, error) {
	if body == nil {
		return []byte{}, true, nil
	}
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) > limit {
		return nil, false, nil
	}
	return data, true, nil
}
