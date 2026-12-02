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

	// ovnGeneveMTUOverhead is the number of bytes subtracted from the physical uplink
	// MTU to derive the OVN overlay (tunnel) MTU. OVN-Kubernetes uses this convention
	// throughout: overlay_mtu = uplink_mtu - ovnGeneveMTUOverhead.
	// Source: HyperShift API field comment for OVNKubernetesConfig.MTU.
	ovnGeneveMTUOverhead = 100

	// defaultOVNOverlayMTU is the OVN overlay MTU used when no explicit value is
	// configured. It corresponds to an uplink of 9001 bytes (AWS jumbo frames)
	// minus the 100-byte Geneve overhead.
	defaultOVNOverlayMTU = 8901

	// standardEthernetMTU is the conventional MTU for standard Ethernet frames.
	// When the required uplink MTU is at or below this value the RHCOS node already
	// has sufficient physical MTU and no NMState override is needed.
	standardEthernetMTU = 1500
)

// RequiredUplinkMTU returns the minimum physical (uplink) MTU that a node must have
// for OVN-Kubernetes to configure its Geneve overlay network correctly.
//
// OVN derives the overlay MTU as: overlay_mtu = uplink_mtu - ovnGeneveMTUOverhead.
// Therefore the inverse is: required_uplink_mtu = overlay_mtu + ovnGeneveMTUOverhead.
//
// overlayMTU == 0 means the cluster uses the default (8901, based on 9001 uplink).
//
// This function is exported so callers can decide whether a node's physical MTU is
// already sufficient (>= RequiredUplinkMTU) and skip the NMState override.
func RequiredUplinkMTU(overlayMTU int32) int32 {
	if overlayMTU <= 0 {
		overlayMTU = defaultOVNOverlayMTU
	}
	return overlayMTU + ovnGeneveMTUOverhead
}

// GenerateAWSLocalZoneMTUMachineConfig generates a MachineConfig that places an NMState
// file on the node to explicitly set the primary NIC MTU to the required uplink value.
//
// # Problem
//
// AWS Local Zones and Wavelength Zones physically support jumbo frames (up to 9001 bytes
// MTU) but RHCOS does not honor DHCP option 26 (interface MTU) automatically. Without an
// explicit NMState configuration, the primary NIC defaults to 1500 bytes at first boot.
// OVN-Kubernetes then fails to configure its Geneve overlay because br-ex — which inherits
// the physical interface MTU — cannot reach the minimum required value:
//
//	required br-ex MTU = overlay_mtu + ovnGeneveMTUOverhead (e.g. 8901 + 100 = 9001)
//
// # Targeted MTU
//
// The function accepts the cluster's configured OVN overlay MTU (from
// HCP.Spec.OperatorConfiguration.ClusterNetworkOperator.OVNKubernetesConfig.MTU).
// When the value is 0 the cluster uses the default (8901, corresponding to a 9001-byte
// uplink). The target physical MTU is computed as overlay_mtu + ovnGeneveMTUOverhead.
//
// If the resulting target is <= 1500 bytes the fix is not needed: standard Ethernet
// already provides sufficient physical MTU for the configured overlay. In that case
// the function returns an empty string and the caller must skip the ConfigMap.
//
// # Interface selector
//
// The NMState file uses driver:ena as the selector so the configuration applies
// regardless of the kernel interface naming scheme:
//   - ens5  — older Nitro instance families (t3, c5, m5, r5)
//   - enp39s0 — newer Nitro instance families (m7i, c7i)
func GenerateAWSLocalZoneMTUMachineConfig(overlayMTU int32) (string, error) {
	targetMTU := RequiredUplinkMTU(overlayMTU)

	// No override needed: even a 1500-byte physical interface is sufficient
	// for the configured overlay MTU.
	if targetMTU <= standardEthernetMTU {
		return "", nil
	}

	nmstateContent := []byte(fmt.Sprintf(`interfaces:
  - name: ""
    type: ethernet
    state: up
    mtu: %d
    match:
      driver:
        - ena
`, targetMTU))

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
