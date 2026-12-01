package vke

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/vmindtech/terraform-provider-portvmind/internal/client"
)

// A public key as age-keygen prints it: "age1" and 58 Bech32 characters.
const testAgePublicKey = "age1ql3z7hjy54pw3hyww5ayyfg7zqgvc7w3j2elw8zmrj2kg5sfn9aqmcac8p"

func TestKubeconfigPublicKeyProblem(t *testing.T) {
	for name, key := range map[string]string{
		"as printed by age-keygen":             testAgePublicKey,
		"read from a file, with its line end":  testAgePublicKey + "\n",
		"with surrounding spaces":              "  " + testAgePublicKey + " ",
		"a longer recipient of another scheme": "age1pq1" + strings.Repeat("q", 1900),
	} {
		if problem := kubeconfigPublicKeyProblem(key); problem != "" {
			t.Errorf("%s: unexpected problem: %s", name, problem)
		}
	}

	const secret = "AGE-SECRET-KEY-1QQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQQ"
	for name, tc := range map[string]struct{ key, want string }{
		"empty":                   {"", "is empty"},
		"only spaces":             {"   ", "is empty"},
		"the secret key":          {secret, "secret key"},
		"the secret key, lower":   {strings.ToLower(secret), "secret key"},
		"an SSH public key":       {"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGq3n8z0f9nq3mYb2xkq0b2m5v7c8d9e0f1a2b3c4d5e6f user@host", "Not an age public key"},
		"too short":               {"age1qqqq", "Not an age public key"},
		"upper case":              {strings.ToUpper(testAgePublicKey), "Not an age public key"},
		"two keys":                {testAgePublicKey + "\n" + testAgePublicKey, "Not an age public key"},
		"longer than VKE accepts": {"age1" + strings.Repeat("q", 4096), "Not an age public key"},
	} {
		problem := kubeconfigPublicKeyProblem(tc.key)
		if !strings.Contains(problem, tc.want) {
			t.Errorf("%s: problem = %q, want it to mention %q", name, problem, tc.want)
		}
		// The value may be a secret; it is never repeated.
		if key := strings.TrimSpace(tc.key); key != "" && strings.Contains(problem, key) {
			t.Errorf("%s: the message repeats the value", name)
		}
	}
}

// A VKE release that does not know the argument answers without a key; so does one that stored none.
func TestKubeconfigPublicKeyStored(t *testing.T) {
	if !kubeconfigPublicKeyStored(testAgePublicKey, testAgePublicKey) {
		t.Error("the key that was sent came back and was not recognized")
	}
	if !kubeconfigPublicKeyStored(testAgePublicKey+"\n", " "+testAgePublicKey) {
		t.Error("surrounding white space must not matter")
	}
	for name, stored := range map[string]string{
		"nothing stored": "",
		"another key":    strings.Replace(testAgePublicKey, "ql3z", "ql3y", 1),
	} {
		if kubeconfigPublicKeyStored(testAgePublicKey, stored) {
			t.Errorf("%s: accepted as the key that was sent", name)
		}
	}
}

// Both kubeconfig attributes are known after every read and apply, also for a state written by a release
// that did not have kubeconfig_encryption and when the kubeconfig cannot be read again.
func TestClusterModelKubeconfig(t *testing.T) {
	const armored = "-----BEGIN AGE ENCRYPTED FILE-----\nYWdlLWVuY3J5cHRpb24ub3JnL3YxCg==\n-----END AGE ENCRYPTED FILE-----\n"
	const yaml = "apiVersion: v1\nkind: Config\n"

	var m clusterResourceModel
	m.setKubeconfig(&client.Kubeconfig{Content: armored, Encryption: client.KubeconfigEncryptionAge})
	if m.Kubeconfig.ValueString() != armored || m.KubeconfigEncryption.ValueString() != "age" {
		t.Errorf("after an encrypted kubeconfig: %q, %q", m.Kubeconfig.ValueString(), m.KubeconfigEncryption.ValueString())
	}

	for name, tc := range map[string]struct {
		prior          types.String
		wantNull       bool
		wantEncryption string
	}{
		"an older state with a plain kubeconfig":      {types.StringValue(yaml), false, ""},
		"an older state with an encrypted kubeconfig": {types.StringValue(armored), false, "age"},
		"no kubeconfig yet":                           {types.StringNull(), true, ""},
		"a kubeconfig that is unknown in the plan":    {types.StringUnknown(), true, ""},
	} {
		var next clusterResourceModel
		next.Kubeconfig, next.KubeconfigEncryption = types.StringUnknown(), types.StringUnknown()
		next.keepKubeconfig(clusterResourceModel{Kubeconfig: tc.prior})
		if next.Kubeconfig.IsUnknown() || next.KubeconfigEncryption.IsUnknown() || next.KubeconfigEncryption.IsNull() {
			t.Errorf("%s: an attribute is not known: %v, %v", name, next.Kubeconfig, next.KubeconfigEncryption)
		}
		if next.Kubeconfig.IsNull() != tc.wantNull || next.KubeconfigEncryption.ValueString() != tc.wantEncryption {
			t.Errorf("%s: kubeconfig null = %v, encryption = %q", name, next.Kubeconfig.IsNull(), next.KubeconfigEncryption.ValueString())
		}
	}
}
