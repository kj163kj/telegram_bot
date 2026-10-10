package api

import (
	"fmt"
	"net/http"
	"strconv"
	webutil "telegram-verify/go-backend/internal/web"
)

func validateDurationField(w http.ResponseWriter, values map[string]any, key string, min, max int64) bool {
	value, exists := values[key]
	if !exists {
		return true
	}
	n, err := strconv.ParseInt(fmt.Sprint(value), 10, 64)
	if err != nil || n < min || n > max {
		webutil.Detail(w, 400, fmt.Sprintf("%s must be %d-%d", key, min, max))
		return false
	}
	return true
}
