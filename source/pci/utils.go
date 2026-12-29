/*
Copyright 2020-2021 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package pci

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"k8s.io/klog/v2"

	nfdv1alpha1 "sigs.k8s.io/node-feature-discovery/api/nfd/v1alpha1"
	"sigs.k8s.io/node-feature-discovery/pkg/utils/hostpath"
)

// Attributes of a pci.device instance that identify the device and its
// placement rather than its type. Each one is published only when it is
// listed in the extraDeviceAttributes config option. Where Kubernetes DRA
// defines a standard device attribute, the name is its resource.kubernetes.io/
// suffix.
const (
	// pciBusIDAttr is the PCI address (domain:bus:device.function) of the
	// device, as named by its sysfs entry. DRA: resource.kubernetes.io/pciBusID.
	pciBusIDAttr = "pciBusID"
	// numaNodeAttr is the NUMA node the device is attached to. It is omitted
	// when the kernel reports no node. DRA: resource.kubernetes.io/numaNode.
	numaNodeAttr = "numaNode"
	// pcieRootAttr is the PCIe root complex (pci<domain>:<bus>) the device
	// sits under. DRA: resource.kubernetes.io/pcieRoot.
	pcieRootAttr = "pcieRoot"
	// pciePathAttr is the '/'-separated list of sysfs path components between
	// the PCIe root complex and the device, root first: usually the root port
	// and any switch ports, and behind Intel VMD also the VMD device and its
	// root bus. It is omitted for a device directly on the root bus, and when
	// the PCIe root complex of the device cannot be determined.
	pciePathAttr = "pciePath"
	// physfnAttr is the PCI address of the parent physical function. It is
	// only present on SR-IOV virtual functions.
	physfnAttr = "physfn"
)

var mandatoryDevAttrs = []string{"class", "vendor", "device", "subsystem_vendor", "subsystem_device"}
var optionalDevAttrs = []string{"sriov_totalvfs", "iommu_group/type", "iommu/intel-iommu/version"}

// Read a single PCI device attribute
// A PCI attribute in this context, maps to the corresponding sysfs file
func readSinglePciAttribute(devPath string, attrName string) (string, error) {
	data, err := os.ReadFile(filepath.Join(devPath, attrName))
	if err != nil {
		return "", fmt.Errorf("failed to read device attribute %s: %w", attrName, err)
	}
	// Strip whitespace and '0x' prefix
	attrVal := strings.TrimSpace(strings.TrimPrefix(string(data), "0x"))

	if attrName == "class" && len(attrVal) > 4 {
		// Take four first characters, so that the programming
		// interface identifier gets stripped from the raw class code
		attrVal = attrVal[0:4]
	}
	return attrVal, nil
}

// Read information of one PCI device. Of the identity and placement
// attributes, only those set in extra are read and published.
func readPciDevInfo(devPath string, extra map[string]bool) (*nfdv1alpha1.InstanceFeature, error) {
	attrs := make(map[string]string)
	for _, attr := range mandatoryDevAttrs {
		attrVal, err := readSinglePciAttribute(devPath, attr)
		if err != nil {
			return nil, fmt.Errorf("failed to read device %s: %w", attr, err)
		}
		attrs[attr] = attrVal
	}
	for _, attr := range optionalDevAttrs {
		attrVal, err := readSinglePciAttribute(devPath, attr)
		if err == nil {
			attrs[attr] = attrVal
		}
	}
	if extra[pciBusIDAttr] {
		attrs[pciBusIDAttr] = filepath.Base(devPath)
	}
	if extra[numaNodeAttr] {
		if numaNode, ok := readNumaNode(devPath); ok {
			attrs[numaNodeAttr] = numaNode
		}
	}
	if extra[pcieRootAttr] || extra[pciePathAttr] {
		if pcieRoot, ports, ok := readPcieTopology(devPath); ok {
			if extra[pcieRootAttr] {
				attrs[pcieRootAttr] = pcieRoot
			}
			if extra[pciePathAttr] && len(ports) > 0 {
				attrs[pciePathAttr] = strings.Join(ports, "/")
			}
		}
	}
	if extra[physfnAttr] {
		if physfn, ok := readPhysfn(devPath); ok {
			attrs[physfnAttr] = physfn
		}
	}
	return nfdv1alpha1.NewInstanceFeature(attrs), nil
}

// readNumaNode returns the NUMA node of the device. The kernel reports -1 when
// the node is unknown; that, and anything that is not a non-negative integer,
// yields ok == false so that an unknown node is never published as a value.
func readNumaNode(devPath string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(devPath, "numa_node"))
	if err != nil {
		return "", false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err == nil && n >= 0 {
		return strconv.Itoa(n), true
	}
	return "", false
}

// readPcieTopology returns the PCIe root complex of the device and the ports
// between that root complex and the device, root first. devPath is the
// <sysfs>/bus/pci/devices/<name> entry; its relative link target is resolved
// lexically from bus/pci/devices, as DRA resolvePCIeRoot does. The root is the
// first component after devices/, and the ports are the components between
// the root and <name>, so a device directly on the root bus has none. It
// yields ok == false when the entry is not a link, the target is absolute, or
// the target is not a devices/pci... path ending in <name>.
func readPcieTopology(devPath string) (string, []string, bool) {
	target, err := os.Readlink(devPath)
	if err != nil {
		return "", nil, false
	}
	if filepath.IsAbs(target) {
		return "", nil, false
	}
	resolved := filepath.Join("bus", "pci", "devices", target)
	if !strings.HasPrefix(resolved, filepath.Join("devices", "pci")) {
		return "", nil, false
	}
	if filepath.Base(resolved) != filepath.Base(devPath) {
		return "", nil, false
	}
	parts := strings.Split(resolved, string(filepath.Separator))
	var ports []string
	if len(parts) > 3 {
		ports = parts[2 : len(parts)-1]
	}
	return parts[1], ports, true
}

// readPhysfn returns the PCI address of the parent physical function of an
// SR-IOV virtual function, taken from the target of its physfn symlink. It
// yields ok == false when the device has no physfn link, or when the link
// does not resolve, so that an address naming no device is never published.
func readPhysfn(devPath string) (string, bool) {
	link := filepath.Join(devPath, "physfn")
	target, err := os.Readlink(link)
	if err != nil {
		return "", false
	}
	if _, err := os.Stat(link); err != nil {
		return "", false
	}
	return filepath.Base(target), true
}

// detectPci detects available PCI devices and retrieves their device attributes,
// including the identity and placement attributes set in extra.
// An error is returned if reading any of the mandatory attributes fails.
func detectPci(extra map[string]bool) ([]nfdv1alpha1.InstanceFeature, error) {
	sysfsBasePath := hostpath.SysfsDir.Path("bus/pci/devices")

	devices, err := os.ReadDir(sysfsBasePath)
	if err != nil {
		return nil, err
	}

	// Iterate over devices
	devInfo := make([]nfdv1alpha1.InstanceFeature, 0, len(devices))
	for _, device := range devices {
		info, err := readPciDevInfo(filepath.Join(sysfsBasePath, device.Name()), extra)
		if err != nil {
			klog.ErrorS(err, "failed to read PCI device info")
			continue
		}
		devInfo = append(devInfo, *info)
	}

	return devInfo, nil
}
