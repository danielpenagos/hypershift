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
// AWS Local Zones and Wavelength Zones physically support jumbo frames (9001 MTU) but
// RHCOS does not honor DHCP option 26 (interface MTU) automatically. Without an explicit
// NMState configuration, the primary NIC defaults to 1500 bytes, which prevents
// OVN-Kubernetes from configuring its Geneve overlay network: the overlay MTU requires
// the physical bridge (br-ex) to be at least overlay_mtu + 58 bytes of Geneve header
// (e.g. 8901 + 58 = 8959), which is unachievable with a 1500-byte physical interface.
//
// The NMState file uses driver:ena as the interface selector so that the configuration
// applies regardless of the interface naming scheme (ens5 on older Nitro instance types,
// enp39s0 on newer ones such as m7i and c7i).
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
