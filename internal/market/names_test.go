package market

import (
	"reflect"
	"testing"
)

func TestCPUName(t *testing.T) {
	cases := map[string]string{
		"12th Gen Intel(R) Core(TM) i7-12700H":                         "Intel Core i7-12700H",
		"12th Gen Intel Core i7-12700H":                                "Intel Core i7-12700H",
		"Intel(R) Core(TM) i5-8250U CPU @ 1.60GHz":                     "Intel Core i5-8250U",
		"Intel(R) Xeon(R) CPU E5-2680 v4 @ 2.40GHz":                    "Intel Xeon E5-2680 v4",
		"AMD Ryzen 9 5900X 12-Core Processor":                          "AMD Ryzen 9 5900X",
		"AMD Ryzen 7 2700 Eight-Core Processor":                        "AMD Ryzen 7 2700",
		"AMD Ryzen 7 5800H with Radeon Graphics         ":              "AMD Ryzen 7 5800H",
		"AMD Ryzen AI 9 HX 370 w/ Radeon 890M":                         "AMD Ryzen AI 9 HX 370",
		"AMD Ryzen Threadripper PRO 5995WX 64-Cores":                   "AMD Ryzen Threadripper PRO 5995WX",
		"Intel(R) Core(TM) Ultra 7 155H":                               "Intel Core Ultra 7 155H",
		"Apple M1 Pro":                                                 "Apple M1 Pro",
		"Intel(R) Pentium(R) CPU G4560 @ 3.50GHz":                      "Intel Pentium G4560",
		"Intel(R) Core(TM)2 Quad CPU    Q6600  @ 2.40GHz":              "Intel Core2 Quad Q6600",
		"Snapdragon(R) X Elite - X1E78100 - Qualcomm(R) Oryon(TM) CPU": "Snapdragon X Elite - X1E78100 - Qualcomm Oryon",
		"AMD FX(tm)-8350 Eight-Core Processor":                         "AMD FX-8350",
		"Genuine Intel(R) CPU 0000 @ 1.90GHz":                          "Intel 0000",
		"AMD A8-7600 Radeon R7, 10 Compute Cores 4C+6G":                "AMD A8-7600 Radeon R7 10 Compute Cores 4C+6G",
		"Intel(R) Celeron(R) N4020 CPU @ 1.10GHz":                      "Intel Celeron N4020",
		"AMD EPYC 7763 64-Core Processor":                              "AMD EPYC 7763",
		"Intel(R) Core(TM) i7-9750H CPU @ 2.60GHz\u00a0":               "Intel Core i7-9750H",
	}
	for in, want := range cases {
		if got := CPUName(in); got != want {
			t.Errorf("CPUName(%q) = %q, ожидалось %q", in, got, want)
		}
	}
}

func TestGPUName(t *testing.T) {
	cases := map[string]string{
		// Blender
		"NVIDIA GeForce RTX 3080":            "GeForce RTX 3080",
		"NVIDIA GeForce RTX 3080 Laptop GPU": "GeForce RTX 3080 Laptop",
		"GeForce GTX 1080 (Display)":         "GeForce GTX 1080",
		"AMD Radeon(TM) Graphics":            "Radeon Graphics",
		"AMD Radeon RX 6800 XT":              "Radeon RX 6800 XT",
		"AMD Radeon RX 480 Graphics":         "Radeon RX 480",
		"Radeon RX480":                       "Radeon RX 480",
		"AMD Radeon(TM) RX Vega 11 Graphics": "Radeon Vega 11",
		"AMD Radeon RX Vega11 Graphics":      "Radeon Vega 11",
		"AMD Radeon RX Vega 56":              "Radeon RX Vega 56",
		"Intel(R) Arc(TM) A770 Graphics":     "Arc A770",
		"Intel(R) Arc(TM) 140V GPU (16GB)":   "Arc 140V 16GB",
		"Intel(R) Arc(TM) Graphics":          "Arc Graphics",
		"Intel(R) Iris(R) Xe Graphics":       "Iris Xe Graphics",
		"Intel Iris Xe Graphics":             "Iris Xe Graphics",
		"Intel(R) UHD Graphics 770":          "UHD Graphics 770",
		"Apple M1 Max (GPU - 32 cores)":      "Apple M1 Max (GPU - 32 cores)",
		"NVIDIA RTX A2000 8GB Laptop GPU":    "RTX A2000 8GB Laptop",
		"AMD Radeon RX 6500 XT [ZLUDA]":      "Radeon RX 6500 XT",
		"NVIDIA GeForce GTX 1060 6GB":        "GeForce GTX 1060 6GB",
		"GeForce RTX 2070 with Max-Q Design": "GeForce RTX 2070 with Max-Q Design",
		// lspci
		"Intel Corporation Alder Lake-P GT2 [Iris Xe Graphics]":                                           "Iris Xe Graphics",
		"NVIDIA Corporation GA104 [GeForce RTX 3070]":                                                     "GeForce RTX 3070",
		"NVIDIA Corporation GA106M [GeForce RTX 3060 Mobile / Max-Q]":                                     "GeForce RTX 3060 Laptop",
		"NVIDIA Corporation AD107M [GeForce RTX 4060 Max-Q / Mobile]":                                     "GeForce RTX 4060 Laptop",
		"Advanced Micro Devices, Inc. [AMD/ATI] Navi 22 [Radeon RX 6700/6700 XT / 6800M]":                 "Radeon RX 6700/6700 XT / 6800M",
		"Advanced Micro Devices, Inc. [AMD/ATI] Cezanne [Radeon Vega Series / Radeon Vega Mobile Series]": "Radeon Vega",
		"Intel Corporation CoffeeLake-H GT2 [UHD Graphics 630]":                                           "UHD Graphics 630",
		// WebGL
		"ANGLE (Intel, Mesa Intel(R) Iris(R) Xe Graphics (ADL GT2), OpenGL 4.6)":               "Iris Xe Graphics",
		"ANGLE (NVIDIA, NVIDIA GeForce RTX 3080 (0x00002206) Direct3D11 vs_5_0 ps_5_0, D3D11)": "GeForce RTX 3080",
		"ANGLE (Apple, ANGLE Metal Renderer: Apple M1 Pro, Unspecified Version)":               "Apple M1 Pro",
		"ANGLE (NVIDIA Corporation, NVIDIA GeForce GTX 1660 Ti/PCIe/SSE2, OpenGL 4.5.0)":       "GeForce GTX 1660 Ti",
		"AMD Radeon Graphics (radeonsi, renoir, LLVM 15.0.7, DRM 3.54, 6.8.0)":                 "Radeon Graphics",
	}
	for in, want := range cases {
		if got := GPUName(in); got != want {
			t.Errorf("GPUName(%q) = %q, ожидалось %q", in, got, want)
		}
	}
}

func TestGPUCandidates(t *testing.T) {
	cases := map[string][]string{
		"GeForce RTX 3070":                 {"GeForce RTX 3070"},
		"Radeon RX 6700/6700 XT / 6800M":   {"Radeon RX 6700", "Radeon RX 6700 XT", "Radeon RX 6800M"},
		"Radeon RX 6800/6800 XT / 6900 XT": {"Radeon RX 6800", "Radeon RX 6800 XT", "Radeon RX 6900 XT"},
	}
	for in, want := range cases {
		if got := GPUCandidates(in); !reflect.DeepEqual(got, want) {
			t.Errorf("GPUCandidates(%q) = %q, ожидалось %q", in, got, want)
		}
	}
}
