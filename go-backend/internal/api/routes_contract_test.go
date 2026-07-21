package api

import (
	"bufio"
	"net/http"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"telegram-verify/go-backend/internal/config"
)

func TestHTTPRouteContract(t *testing.T) {
	file, err := os.Open("testdata/http_routes.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	expected := make([]string, 0, 84)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		if line := strings.TrimSpace(scanner.Text()); line != "" {
			expected = append(expected, line)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}

	server := New(config.Load(), nil)
	actual := make([]string, 0, len(expected))
	err = chi.Walk(server.routes(), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method != "*" && !strings.HasPrefix(route, "/uploads/") && !strings.HasPrefix(route, "/api/uploads/") {
			actual = append(actual, method+" "+route)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(expected)
	sort.Strings(actual)
	if strings.Join(actual, "\n") != strings.Join(expected, "\n") {
		t.Fatalf("HTTP route contract changed\nexpected:\n%s\nactual:\n%s", strings.Join(expected, "\n"), strings.Join(actual, "\n"))
	}
}
