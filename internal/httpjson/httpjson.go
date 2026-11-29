// Package httpjson writes JSON HTTP responses.
package httpjson

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// Write sends v as a JSON body with the given status. An unencodable v is a 500.
func Write(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, fmt.Sprintf("encode: %v", err), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	fmt.Fprintln(w, string(b))
}
