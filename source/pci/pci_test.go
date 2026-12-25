/*
Copyright 2021 The Kubernetes Authors.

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
	"maps"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	nfdv1alpha1 "sigs.k8s.io/node-feature-discovery/api/nfd/v1alpha1"
	"sigs.k8s.io/node-feature-discovery/pkg/utils/hostpath"
	"sigs.k8s.io/node-feature-discovery/source"
)

func TestSingletonPciSource(t *testing.T) {
	assert.Equal(t, src.Name(), Name)

	// Check that GetLabels works with empty features
	src.features = nil
	l, err := src.GetLabels()

	assert.Nil(t, err, err)
	assert.Empty(t, l)
}

// withDeviceAttrs returns a copy of features with attrs(i) added to the
// attributes of the i-th pci.device instance.
func withDeviceAttrs(t *testing.T, features *nfdv1alpha1.Features, attrs func(i int) map[string]string) *nfdv1alpha1.Features {
	t.Helper()
	f := features.DeepCopy()
	elems := f.Instances[DeviceFeature].Elements
	for i := range elems {
		maps.Copy(elems[i].Attributes, attrs(i))
	}
	return f
}

func TestPciSource(t *testing.T) {
	// Specify expected "raw" features. These are always the same for the same
	// mocked sysfs.
	expectedFeatures := map[string]*nfdv1alpha1.Features{
		"rootfs-empty": {
			Flags:      map[string]nfdv1alpha1.FlagFeatureSet{},
			Attributes: map[string]nfdv1alpha1.AttributeFeatureSet{},
			Instances:  map[string]nfdv1alpha1.InstanceFeatureSet{},
		},
		"rootfs-1": {
			Flags:      map[string]nfdv1alpha1.FlagFeatureSet{},
			Attributes: map[string]nfdv1alpha1.AttributeFeatureSet{},
			Instances: map[string]nfdv1alpha1.InstanceFeatureSet{
				"device": {
					Elements: []nfdv1alpha1.InstanceFeature{
						{
							Attributes: map[string]string{
								"class":            "0880",
								"device":           "2021",
								"subsystem_device": "35cf",
								"subsystem_vendor": "8086",
								"vendor":           "8086",
							},
						},
						{
							Attributes: map[string]string{
								"class":            "ff00",
								"device":           "a1ed",
								"subsystem_device": "35cf",
								"subsystem_vendor": "8086",
								"vendor":           "8086",
							},
						},
						{
							Attributes: map[string]string{
								"class":            "0106",
								"device":           "a1d2",
								"subsystem_device": "35cf",
								"subsystem_vendor": "8086",
								"vendor":           "8086",
							},
						},
						{
							Attributes: map[string]string{
								"class":            "1180",
								"device":           "a1b1",
								"subsystem_device": "35cf",
								"subsystem_vendor": "8086",
								"vendor":           "8086",
							},
						},
						{
							Attributes: map[string]string{
								"class":            "0780",
								"device":           "a1ba",
								"subsystem_device": "35cf",
								"subsystem_vendor": "8086",
								"vendor":           "8086",
							},
						},
						{
							Attributes: map[string]string{
								"class":            "0604",
								"device":           "a193",
								"subsystem_device": "35cf",
								"subsystem_vendor": "8086",
								"vendor":           "8086",
							},
						},
						{
							Attributes: map[string]string{
								"class":            "0c80",
								"device":           "a1a4",
								"subsystem_device": "35cf",
								"subsystem_vendor": "8086",
								"vendor":           "8086",
							},
						},
						{
							Attributes: map[string]string{
								"class":            "0300",
								"device":           "2000",
								"subsystem_device": "2000",
								"subsystem_vendor": "1a03",
								"vendor":           "1a03",
							},
						},
						{
							Attributes: map[string]string{
								"class":                     "0b40",
								"device":                    "37c8",
								"iommu/intel-iommu/version": "1:0",
								"iommu_group/type":          "identity",
								"sriov_totalvfs":            "16",
								"subsystem_device":          "35cf",
								"subsystem_vendor":          "8086",
								"vendor":                    "8086",
							},
						},
						{
							Attributes: map[string]string{
								"class":            "0200",
								"device":           "37d2",
								"sriov_totalvfs":   "32",
								"subsystem_device": "35cf",
								"subsystem_vendor": "8086",
								"vendor":           "8086",
							},
						},
					},
				},
			},
		},
	}

	// The rootfs-1 devices, in the order detectPci returns them, are all on
	// NUMA node 0. Their sysfs entries are directories rather than links, and
	// none is a VF, so pcieRoot, pciePath and physfn never appear.
	rootfs1BusIDs := []string{"0000:00:04.0", "0000:00:11.1", "0000:00:11.5", "0000:00:14.2", "0000:00:16.0", "0000:00:1c.0", "0000:00:1f.5", "0000:02:00.0", "0000:3b:00.0", "0000:3f:00.0"}
	allExtra := withDeviceAttrs(t, expectedFeatures["rootfs-1"], func(i int) map[string]string {
		return map[string]string{"pciBusID": rootfs1BusIDs[i], "numaNode": "0"}
	})
	numaOnly := withDeviceAttrs(t, expectedFeatures["rootfs-1"], func(int) map[string]string {
		return map[string]string{"numaNode": "0"}
	})
	withExtra := func(names ...string) *Config {
		c := newDefaultConfig()
		c.ExtraDeviceAttributes = names
		return c
	}
	defaultLabels := source.FeatureLabels{
		"0300_1a03.present":       true,
		"0b40_8086.present":       true,
		"0b40_8086.sriov.capable": true,
	}

	// Specify test cases
	tests := []struct {
		name           string
		config         *Config
		rootfs         string
		features       *nfdv1alpha1.Features
		expectErr      bool
		expectedLabels source.FeatureLabels
	}{
		{
			name:           "detect with default config",
			rootfs:         "rootfs-1",
			expectedLabels: defaultLabels,
		},
		{
			name:           "extra device attributes listed",
			rootfs:         "rootfs-1",
			config:         withExtra("pciBusID", "numaNode", "pcieRoot", "pciePath", "physfn"),
			features:       allExtra,
			expectedLabels: defaultLabels,
		},
		{
			name:           "unknown extra device attribute ignored",
			rootfs:         "rootfs-1",
			config:         withExtra("numaNode", "foo"),
			features:       numaOnly,
			expectedLabels: defaultLabels,
		},
		{
			name:   "test config with empty DeviceLabelFields",
			rootfs: "rootfs-1",
			config: &Config{
				DeviceClassWhitelist: []string{"0c"},
				DeviceLabelFields:    []string{},
			},
			expectedLabels: source.FeatureLabels{
				"0c80_8086.present": true,
			},
		},
		{
			name:   "test config with empty DeviceLabelFields",
			rootfs: "rootfs-1",
			config: &Config{
				DeviceClassWhitelist: []string{"0c"},
				DeviceLabelFields:    []string{},
			},
			expectedLabels: source.FeatureLabels{
				"0c80_8086.present": true,
			},
		},
		{
			name:   "test config with only invalid DeviceLabelFields",
			rootfs: "rootfs-1",
			config: &Config{
				DeviceClassWhitelist: []string{"0c"},
				DeviceLabelFields:    []string{"foo", "bar"},
			},
			expectedLabels: source.FeatureLabels{
				"0c80_8086.present": true,
			},
		},
		{
			name:   "test config with some invalid DeviceLabelFields",
			rootfs: "rootfs-1",
			config: &Config{
				DeviceClassWhitelist: []string{"0c"},
				DeviceLabelFields:    []string{"foo", "class"},
			},
			expectedLabels: source.FeatureLabels{
				"0c80.present": true,
			},
		},
		{
			name:   "new attrs rejected as label fields",
			rootfs: "rootfs-1",
			config: &Config{
				DeviceClassWhitelist:  []string{"0b40"},
				DeviceLabelFields:     []string{"pciBusID", "numaNode", "pcieRoot", "pciePath", "physfn", "vendor"},
				ExtraDeviceAttributes: []string{"pciBusID", "numaNode", "pcieRoot", "pciePath", "physfn"},
			},
			features: allExtra,
			expectedLabels: source.FeatureLabels{
				"8086.present":       true,
				"8086.sriov.capable": true,
			},
		},
		{
			name:           "test empty sysfs",
			rootfs:         "rootfs-empty",
			expectErr:      true,
			expectedLabels: source.FeatureLabels{},
		},
	}

	// Run test cases
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mockSysfsPath := filepath.Join("..", "..", "testdata", "source", "pci", tc.rootfs, "sys")
			hostpath.SysfsDir = hostpath.HostDir(mockSysfsPath)

			config := tc.config
			if config == nil {
				config = newDefaultConfig()
			}
			testSrc := pciSource{config: config}

			// Discover mock PCI devices
			err := testSrc.Discover()
			if tc.expectErr {
				assert.NotNil(t, err, err)
			} else {
				assert.Nil(t, err, err)
			}

			// Check features
			want := tc.features
			if want == nil {
				want = expectedFeatures[tc.rootfs]
			}
			f := testSrc.GetFeatures()
			assert.Equal(t, want, f)

			// Check labels
			l, err := testSrc.GetLabels()
			assert.Nil(t, err, err)
			assert.Equal(t, tc.expectedLabels, l)
		})
	}
}

func TestEnabledExtraDevAttrs(t *testing.T) {
	testCases := []struct {
		name     string
		names    []string
		expected []string
	}{
		{
			name:     "nil list enables none",
			names:    nil,
			expected: nil,
		},
		{
			name:     "all five names enabled",
			names:    []string{"pciBusID", "numaNode", "pcieRoot", "pciePath", "physfn"},
			expected: []string{"pciBusID", "numaNode", "pcieRoot", "pciePath", "physfn"},
		},
		{
			name:     "unknown and miscased names dropped",
			names:    []string{"foo", "physfn", "pcieroot", "PCIBusID", "vendor", "numa_node"},
			expected: []string{"physfn"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var enabled []string
			for name, on := range enabledExtraDevAttrs(tc.names) {
				if on {
					enabled = append(enabled, name)
				}
			}
			assert.ElementsMatch(t, tc.expected, enabled)
		})
	}
}
