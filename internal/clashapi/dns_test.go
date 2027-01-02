package clashapi

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestQueryDNSParsesResponse(t *testing.T) {
	var gotName, gotType, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/dns/query" || r.Method != http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		gotName = r.URL.Query().Get("name")
		gotType = r.URL.Query().Get("type")
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{
			"Status": 0,
			"Question": [{"Name": "openai.com.", "QType": 1, "QClass": 1}],
			"Answer": [
				{"Name": "openai.com.", "Type": 1, "Class": 1, "TTL": 1, "Data": "198.18.0.42"}
			]
		}`))
	}))
	t.Cleanup(srv.Close)

	port := srv.Listener.Addr().(*net.TCPAddr).Port
	c := New("127.0.0.1", port, "secret-token")
	res, err := c.QueryDNS(context.Background(), "openai.com", "a")
	if err != nil {
		t.Fatalf("QueryDNS: %v", err)
	}
	if gotName != "openai.com" || gotType != "A" || gotAuth != "Bearer secret-token" {
		t.Fatalf("unexpected query params: name=%q type=%q auth=%q", gotName, gotType, gotAuth)
	}
	if res.Status != 0 || len(res.Answers) != 1 || res.Answers[0].Data != "198.18.0.42" || res.Answers[0].TTL != 1 {
		t.Fatalf("unexpected DNSQueryResult: %+v", res)
	}
}
