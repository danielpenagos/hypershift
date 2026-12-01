package karpenterignition

import (
	"encoding/base64"
	"strings"
	"testing"

	. "github.com/onsi/gomega"

	"sigs.k8s.io/yaml"
)

func TestGenerateAWSLocalZoneMTUMachineConfig(t *testing.T) {
	g := NewWithT(t)

	manifest, err := GenerateAWSLocalZoneMTUMachineConfig()
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(manifest).ToNot(BeEmpty())

	// Parse as generic map to validate structure without importing MachineConfig types.
	// The YAML encoder expands runtime.RawExtension inline, so spec.config contains the
	// full ignition object rather than a raw bytes field.
	var mc map[string]interface{}
	g.Expect(yaml.Unmarshal([]byte(manifest), &mc)).To(Succeed())

	g.Expect(mc["kind"]).To(Equal("MachineConfig"))
	g.Expect(mc["apiVersion"]).To(ContainSubstring("machineconfiguration.openshift.io"))

	name, _, _ := nestedString(mc, "metadata", "name")
	g.Expect(name).To(Equal(awsLocalZoneMTUMachineConfigName))

	// The ignition version must be present in spec.config.ignition.version
	ignitionVersion, _, _ := nestedString(mc, "spec", "config", "ignition", "version")
	g.Expect(ignitionVersion).To(Equal(awsLocalZoneIgnitionVersion))

	// The NMState file path must appear in the manifest
	g.Expect(manifest).To(ContainSubstring(awsLocalZoneMTUNMStatePath))

	// Decode the base64 file contents and validate the NMState config.
	// The source field appears as "data:...;base64,<data>" in the manifest.
	g.Expect(manifest).To(ContainSubstring("base64,"))
	parts := strings.SplitN(manifest, "base64,", 2)
	g.Expect(parts).To(HaveLen(2))
	b64data := strings.SplitN(parts[1], "\n", 2)[0]
	decoded, decodeErr := base64.StdEncoding.DecodeString(b64data)
	g.Expect(decodeErr).ToNot(HaveOccurred())
	decodedStr := string(decoded)

	// MTU value 9001 must be in the NMState config
	g.Expect(decodedStr).To(ContainSubstring("9001"))

	// The ENA driver selector must be in the NMState config so that it applies
	// to both ens5 (older Nitro instances) and enp39s0 (newer m7i/c7i instances)
	g.Expect(decodedStr).To(ContainSubstring("ena"))
}

// nestedString is a helper to navigate a nested map[string]interface{}.
func nestedString(obj map[string]interface{}, fields ...string) (string, bool, error) {
	cur := obj
	for i, field := range fields {
		if i == len(fields)-1 {
			v, ok := cur[field]
			if !ok {
				return "", false, nil
			}
			s, ok := v.(string)
			return s, ok, nil
		}
		next, ok := cur[field]
		if !ok {
			return "", false, nil
		}
		cur, ok = next.(map[string]interface{})
		if !ok {
			return "", false, nil
		}
	}
	return "", false, nil
}
