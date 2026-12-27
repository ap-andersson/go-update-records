package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/glesys/glesys-go/v8"
)

func TestParseDomains(t *testing.T) {
	got, err := parseDomains("example.com#@,www, * | example.org#home")
	if err != nil {
		t.Fatal(err)
	}
	want := []DomainHosts{
		{Domain: "example.com", Hosts: []string{"@", "www", "*"}},
		{Domain: "example.org", Hosts: []string{"home"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	for _, value := range []string{"", " ", "example.com", "example.com#", "#www", "example.com#www|", "example.com#a,,b", "a.com#x#y"} {
		if _, err := parseDomains(value); err == nil {
			t.Errorf("expected an error for %q", value)
		}
	}
}

func TestValidateConfiguration(t *testing.T) {
	valid := Configurations{
		GLESYS_USERNAME:      "cl12345",
		GLESYS_APIKEY:        "key",
		GLESYS_USE_PUBLIC_IP: true,
		GLESYS_INTERVAL:      300,
		GLESYS_DOMAINS:       "example.com#www",
	}
	if _, err := validateConfiguration(valid); err != nil {
		t.Errorf("valid configuration was rejected: %s", err)
	}

	tests := map[string]func(*Configurations){
		"GLESYS_USERNAME":       func(c *Configurations) { c.GLESYS_USERNAME = "" },
		"GLESYS_APIKEY":         func(c *Configurations) { c.GLESYS_APIKEY = "" },
		"GLESYS_INTERVAL":       func(c *Configurations) { c.GLESYS_INTERVAL = 0 },
		"GLESYS_IP_STARTS_WITH": func(c *Configurations) { c.GLESYS_USE_PUBLIC_IP = false },
		"GLESYS_DOMAINS":        func(c *Configurations) { c.GLESYS_DOMAINS = "example.com" },
	}
	for name, change := range tests {
		configuration := valid
		change(&configuration)
		if _, err := validateConfiguration(configuration); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("expected an error about %s, got %v", name, err)
		}
	}
}

func TestGetPublicIp(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"valid", http.StatusOK, "203.0.113.7\n", "203.0.113.7"},
		{"error status", http.StatusBadGateway, "203.0.113.7", ""},
		{"not an IP", http.StatusOK, "<html>", ""},
		{"IPv6", http.StatusOK, "2001:db8::1", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(test.status)
				io.WriteString(w, test.body)
			}))
			defer server.Close()

			got, err := getPublicIp(context.Background(), server.URL)
			if test.want == "" {
				if err == nil {
					t.Errorf("expected an error, got %s", got)
				}
				return
			}
			if err != nil || got.String() != test.want {
				t.Errorf("got %s, %v, want %s", got, err, test.want)
			}
		})
	}
}

func TestUpdateDomain(t *testing.T) {
	var updates []glesys.UpdateRecordParams
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/domain/listrecords":
			// The MX record comes first and must not be touched.
			io.WriteString(w, `{"response":{"records":[
				{"recordid":1,"domainname":"example.com","host":"@","type":"MX","data":"10 mail.example.com.","ttl":3600},
				{"recordid":2,"domainname":"example.com","host":"@","type":"A","data":"198.51.100.1","ttl":3600},
				{"recordid":3,"domainname":"example.com","host":"www","type":"A","data":"203.0.113.7","ttl":3600},
				{"recordid":4,"domainname":"example.com","host":"txt","type":"TXT","data":"hello","ttl":3600},
				{"recordid":5,"domainname":"example.com","host":"multi","type":"A","data":"198.51.100.1","ttl":3600},
				{"recordid":6,"domainname":"example.com","host":"multi","type":"A","data":"203.0.113.7","ttl":3600},
				{"recordid":7,"domainname":"example.com","host":"multi","type":"A","data":"198.51.100.2","ttl":3600}]}}`)
		case "/domain/updaterecord":
			var params glesys.UpdateRecordParams
			if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
				t.Error(err)
			}
			updates = append(updates, params)
			io.WriteString(w, `{"response":{"record":{}}}`)
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
	}))
	defer server.Close()

	client := glesys.NewClient("user", "key", "test")
	if err := client.SetBaseURL(server.URL); err != nil {
		t.Fatal(err)
	}
	domain := DomainHosts{Domain: "example.com", Hosts: []string{"@", "www", "txt", "missing", "multi"}}

	for _, test := range []struct{ configuredTtl, wantTtl int }{{0, 3600}, {300, 300}} {
		updates = nil
		skipped := updateDomain(context.Background(), client, domain, net.ParseIP("203.0.113.7"), test.configuredTtl)

		if want := []string{"www.example.com", "multi.example.com (6)"}; !reflect.DeepEqual(skipped, want) {
			t.Errorf("skipped %v, want %v", skipped, want)
		}
		want := []glesys.UpdateRecordParams{
			{RecordID: 2, Host: "@", Data: "203.0.113.7", TTL: test.wantTtl},
			{RecordID: 5, Host: "multi", Data: "203.0.113.7", TTL: test.wantTtl},
			{RecordID: 7, Host: "multi", Data: "203.0.113.7", TTL: test.wantTtl},
		}
		if !reflect.DeepEqual(updates, want) {
			t.Errorf("updates %+v, want %+v", updates, want)
		}
	}
}
