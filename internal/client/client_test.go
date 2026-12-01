package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testAgePublicKey = "age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p"

// testCloud is one server standing in for Keystone and for the VKE API below /api/v1.
func testCloud(t *testing.T, vke http.HandlerFunc) *VKEClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v3/auth/tokens" {
			w.Header().Set("X-Subject-Token", "keystone-token")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"token":{}}`)
			return
		}
		if got := r.Header.Get("X-Auth-Token"); got != "keystone-token" {
			t.Errorf("%s %s: X-Auth-Token = %q", r.Method, r.URL.Path, got)
		}
		vke(w, r)
	}))
	t.Cleanup(srv.Close)
	c, err := New(Config{
		Endpoint: srv.URL + "/api/v1", AuthURL: srv.URL,
		ApplicationCredentialID: "ac-1", ApplicationCredentialSecret: "app-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// The key travels as kubeconfigPublicKey, and what VKE stored comes back for the caller to compare.
func TestCreateClusterSendsTheKubeconfigPublicKey(t *testing.T) {
	c := testCloud(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/cluster" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body["kubeconfigPublicKey"] != testAgePublicKey {
			t.Errorf("kubeconfigPublicKey = %v", body["kubeconfigPublicKey"])
		}
		_, _ = io.WriteString(w, `{"data":{"cluster_uuid":"cid-1","cluster_name":"demo","cluster_status":"CREATING","kubeconfig_public_key":"`+testAgePublicKey+`"}}`)
	})

	out, err := c.CreateCluster(context.Background(), CreateClusterRequest{ClusterName: "demo", KubeconfigPublicKey: testAgePublicKey})
	if err != nil {
		t.Fatal(err)
	}
	if out.ClusterUUID != "cid-1" || out.KubeconfigPublicKey != testAgePublicKey {
		t.Fatalf("unexpected answer: %+v", *out)
	}
}

// Without a key the field is left out, as before, and the answer of a VKE release that does not know
// the field decodes to no stored key.
func TestCreateClusterWithoutAKeyLeavesTheFieldOut(t *testing.T) {
	c := testCloud(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), "kubeconfigPublicKey") {
			t.Errorf("the request names the field although no key is set: %s", raw)
		}
		_, _ = io.WriteString(w, `{"data":{"cluster_uuid":"cid-1","cluster_name":"demo","cluster_status":"CREATING"}}`)
	})

	out, err := c.CreateCluster(context.Background(), CreateClusterRequest{ClusterName: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if out.KubeconfigPublicKey != "" {
		t.Fatalf("stored key = %q, want none", out.KubeconfigPublicKey)
	}
}

func TestGetKubeconfig(t *testing.T) {
	const armored = "-----BEGIN AGE ENCRYPTED FILE-----\nYWdlLWVuY3J5cHRpb24ub3JnL3YxCg==\n-----END AGE ENCRYPTED FILE-----\n"
	const yaml = "apiVersion: v1\nkind: Config\nclusters: []\n"

	for name, tc := range map[string]struct {
		header, body, want string
	}{
		"plain kubeconfig":                            {"", yaml, ""},
		"age file, named in the header":               {"age", armored, "age"},
		"age file from a proxy that drops the header": {"", armored, "age"},
		"age file after leading white space":          {"", "\n" + armored, "age"},
	} {
		t.Run(name, func(t *testing.T) {
			c := testCloud(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1/kubeconfig/cid-1" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				if tc.header != "" {
					w.Header().Set("X-Kubeconfig-Encryption", tc.header)
				}
				_, _ = io.WriteString(w, tc.body)
			})

			got, err := c.GetKubeconfig(context.Background(), "cid-1")
			if err != nil {
				t.Fatal(err)
			}
			if got.Content != tc.body {
				t.Errorf("content was changed: %q", got.Content)
			}
			if got.Encryption != tc.want {
				t.Errorf("encryption = %q, want %q", got.Encryption, tc.want)
			}
		})
	}

	t.Run("an error answer is not taken for a kubeconfig", func(t *testing.T) {
		c := testCloud(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"message":"forbidden"}}`)
		})
		got, err := c.GetKubeconfig(context.Background(), "cid-1")
		if err == nil || got != nil {
			t.Fatalf("got %+v, %v", got, err)
		}
	})
}
