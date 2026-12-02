package karpenterignition

import (
	"encoding/base64"
	"strings"
	"testing"

	. "github.com/onsi/gomega"

	"sigs.k8s.io/yaml"
)

func TestGenerateAWSLocalZoneMTUMachineConfig(t *testing.T) {
	testCases := map[string]struct {
		overlayMTU      int32
		expectedMTU     string
		expectEmpty     bool
	}{
		"default overlay MTU (0) generates config with 9001 uplink MTU": {
			overlayMTU:  0,
			expectedMTU: "9001", // 8901 (default) + 100 overhead
		},
		"explicit overlay MTU 8901 generates config with 9001 uplink MTU": {
			overlayMTU:  8901,
			expectedMTU: "9001",
		},
		"custom overlay MTU 4800 generates config with 4900 uplink MTU": {
			overlayMTU:  4800,
			expectedMTU: "4900", // 4800 + 100 overhead
		},
		"low overlay MTU requiring uplink <= 1500 returns empty (no override needed)": {
			overlayMTU:  1400,
			expectEmpty: true, // 1400 + 100 = 1500, standard Ethernet is sufficient
		},
		"overlay MTU requiring exactly 1500 uplink returns empty": {
			overlayMTU:  1400,
			expectEmpty: true,
		},
		"overlay MTU requiring uplink > 1500 generates config": {
			overlayMTU:  1401,
			expectedMTU: "1501",
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			g := NewWithT(t)

			manifest, err := GenerateAWSLocalZoneMTUMachineConfig(tc.overlayMTU)
			g.Expect(err).ToNot(HaveOccurred())

			if tc.expectEmpty {
				g.Expect(manifest).To(BeEmpty())
				return
			}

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

			// The computed uplink MTU must be in the NMState config
			g.Expect(decodedStr).To(ContainSubstring(tc.expectedMTU))

			// The ENA driver selector must be in the NMState config so that it applies
			// to both ens5 (older Nitro instances) and enp39s0 (newer m7i/c7i instances)
			g.Expect(decodedStr).To(ContainSubstring("ena"))
		})
	}
}

func TestRequiredUplinkMTU(t *testing.T) {
	testCases := map[string]struct {
		overlayMTU int32
		expected   int32
	}{
		"zero uses default overlay MTU (8901) giving 9001":   {overlayMTU: 0, expected: 9001},
		"explicit 8901 gives 9001":                           {overlayMTU: 8901, expected: 9001},
		"custom 4800 gives 4900":                             {overlayMTU: 4800, expected: 4900},
		"1400 gives exactly 1500 (standard Ethernet)":        {overlayMTU: 1400, expected: 1500},
		"1401 gives 1501 (requires jumbo frames)":            {overlayMTU: 1401, expected: 1501},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			g := NewWithT(t)
			g.Expect(RequiredUplinkMTU(tc.overlayMTU)).To(Equal(tc.expected))
		})
	}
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
