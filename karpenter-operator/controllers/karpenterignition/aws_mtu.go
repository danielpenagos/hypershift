package karpenterignition

import (
	"fmt"

	"github.com/openshift/hypershift/control-plane-operator/controllers/hostedcontrolplane/ignition"
	"github.com/openshift/hypershift/support/api"

	mcfgv1 "github.com/openshift/api/machineconfiguration/v1"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	"github.com/clarketm/json"
	ignitionapi "github.com/coreos/ignition/v2/config/v3_2/types"
	"github.com/vincent-petithory/dataurl"
)

const (
	awsLocalZoneMTUMachineConfigName = "99-aws-local-zone-mtu"
	awsLocalZoneMTUNMStatePath       = "/etc/nmstate/99-local-zone-mtu.yml"
	awsLocalZoneIgnitionVersion      = "3.2.0"
)

// GenerateAWSLocalZoneMTUMachineConfig generates a MachineConfig that places an NMState
// file on the node to set MTU 9001 on the primary network interface.
//
// # Physical MTU in AWS Local Zones
//
// As of this writing, every AWS Local Zone and Wavelength Zone exclusively offers
// Nitro-based instance types (c5, m5, r5, t3, c7i, m7i, and similar generations).
// Nitro instances support jumbo frames with a physical MTU of 9001 bytes, identical
// to the standard AWS VPC jumbo-frame MTU in the parent region. This was verified
// across all opted-in Local Zones in us-east-1 (Bogotá, Buenos Aires, Chicago, Dallas,
// Houston, Lima, Miami, Querétaro, Santiago) and in us-west-2, ap-northeast-1,
// ap-southeast-2, eu-central-1, eu-north-1, ap-south-1, and ap-southeast-1.
// No pre-Nitro (legacy) instance types were found in any of these zones.
//
// # Why RHCOS does not auto-configure the MTU
//
// RHCOS does not honor DHCP option 26 (interface MTU) automatically. Without an explicit
// NMState configuration, the primary NIC defaults to 1500 bytes at first boot, which
// prevents OVN-Kubernetes from configuring its Geneve overlay network. The standard
// ROSA HCP overlay MTU is 8901 bytes (9001 uplink − 100 bytes of Geneve overhead),
// which requires br-ex to reach at least 8959 bytes — unachievable with a 1500-byte
// physical interface. This NMState file sets the interface to 9001 so that OVN can
// configure the overlay correctly, matching the behavior of main-region nodes that
// automatically receive 9001 bytes via DHCP.
//
// # Interface selector
//
// The NMState file uses driver:ena as the selector so the configuration applies
// regardless of the kernel interface naming scheme:
//   - ens5    — older Nitro instance families (t3, c5, m5, r5)
//   - enp39s0 — newer Nitro instance families (m7i, c7i)
func GenerateAWSLocalZoneMTUMachineConfig() (string, error) {
	nmstateContent := []byte(`interfaces:
  - name: ""
    type: ethernet
    state: up
    mtu: 9001
    match:
      driver:
        - ena
`)

	ignConfig := ignitionapi.Config{
		Ignition: ignitionapi.Ignition{
			Version: awsLocalZoneIgnitionVersion,
		},
		Storage: ignitionapi.Storage{
			Files: []ignitionapi.File{
				awsLocalZoneMTUFile(nmstateContent),
			},
		},
	}

	serializedConfig, err := json.Marshal(&ignConfig)
	if err != nil {
		return "", fmt.Errorf("failed to serialize aws local zone MTU ignition config: %w", err)
	}

	mc := &mcfgv1.MachineConfig{
		ObjectMeta: metav1.ObjectMeta{
			Name: awsLocalZoneMTUMachineConfigName,
		},
	}
	ignition.SetMachineConfigLabels(mc)
	mc.Spec.Config.Raw = serializedConfig

	mc.APIVersion = mcfgv1.SchemeGroupVersion.String()
	mc.Kind = "MachineConfig"

	encoded, err := api.CompatibleYAMLEncode(mc, api.YamlSerializer)
	if err != nil {
		return "", fmt.Errorf("failed to serialize aws local zone MTU machine config: %w", err)
	}

	return string(encoded), nil
}

func awsLocalZoneMTUFile(contents []byte) ignitionapi.File {
	mode := 0644
	return ignitionapi.File{
		Node: ignitionapi.Node{
			Path:      awsLocalZoneMTUNMStatePath,
			Overwrite: ptr.To(true),
		},
		FileEmbedded1: ignitionapi.FileEmbedded1{
			Mode: &mode,
			Contents: ignitionapi.Resource{
				Source: ptr.To(dataurl.EncodeBytes(contents)),
			},
		},
	}
}
