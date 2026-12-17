// d3d11test.cpp — Minimal D3D11 capability test
// Build: cl /utf-8 /O2 /MT /EHsc d3d11test.cpp /link d3d11.lib dxgi.lib /OUT:d3d11test.exe

#include <stdio.h>
#include <windows.h>
#include <d3d11.h>

int main() {
    printf("=== D3D11 Capability Test ===\n\n");

    // Test 1: D3D11CreateDevice with HARDWARE driver
    printf("[1] D3D11CreateDevice (HARDWARE)...\n");
    ID3D11Device* device = NULL;
    ID3D11DeviceContext* ctx = NULL;
    D3D_FEATURE_LEVEL featureLevel;

    HRESULT hr = D3D11CreateDevice(
        NULL, D3D_DRIVER_TYPE_HARDWARE, NULL, 0,
        NULL, 0, D3D11_SDK_VERSION,
        &device, &featureLevel, &ctx);

    if (SUCCEEDED(hr)) {
        printf("    SUCCESS  FeatureLevel = %d_%d\n",
               featureLevel >> 12, (featureLevel >> 8) & 0xF);
        device->Release();
        ctx->Release();
    } else {
        printf("    FAILED   hr = 0x%08X\n", (unsigned)hr);
    }

    // Test 2: With BGRA_SUPPORT flag (same as d3d11render.dll uses)
    printf("[2] D3D11CreateDevice (HARDWARE + BGRA_SUPPORT)...\n");
    hr = D3D11CreateDevice(
        NULL, D3D_DRIVER_TYPE_HARDWARE, NULL, D3D11_CREATE_DEVICE_BGRA_SUPPORT,
        NULL, 0, D3D11_SDK_VERSION,
        &device, &featureLevel, &ctx);

    if (SUCCEEDED(hr)) {
        printf("    SUCCESS  FeatureLevel = %d_%d\n",
               featureLevel >> 12, (featureLevel >> 8) & 0xF);

        // Test 3: Get adapter info
        IDXGIDevice* dxgiDev = NULL;
        if (SUCCEEDED(device->QueryInterface(__uuidof(IDXGIDevice), (void**)&dxgiDev))) {
            IDXGIAdapter* adapter = NULL;
            dxgiDev->GetAdapter(&adapter);
            DXGI_ADAPTER_DESC desc;
            adapter->GetDesc(&desc);
            wprintf(L"    Adapter: %s\n", desc.Description);
            printf("    VRAM: %llu MB\n", desc.DedicatedVideoMemory / 1024 / 1024);
            adapter->Release();
            dxgiDev->Release();
        }

        device->Release();
        ctx->Release();
    } else {
        printf("    FAILED   hr = 0x%08X\n", (unsigned)hr);
    }

    // Test 3: WARP (software) fallback
    printf("[3] D3D11CreateDevice (WARP software)...\n");
    hr = D3D11CreateDevice(
        NULL, D3D_DRIVER_TYPE_WARP, NULL, 0,
        NULL, 0, D3D11_SDK_VERSION,
        &device, &featureLevel, &ctx);

    if (SUCCEEDED(hr)) {
        printf("    SUCCESS  FeatureLevel = %d_%d\n",
               featureLevel >> 12, (featureLevel >> 8) & 0xF);
        device->Release();
        ctx->Release();
    } else {
        printf("    FAILED   hr = 0x%08X\n", (unsigned)hr);
    }

    printf("\n=== Test Complete ===\n");
    printf("Press Enter to exit...");
    getchar();
    return 0;
}
