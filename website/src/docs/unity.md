---
title: "Unity SDK"
description: "Generate a Unity Package Manager package with a C# runtime assembly, stable asset IDs, and cancellable requests."
group: "SDK guides"
order: 29
label: "Unity"
---

## Generate the package

Use [Bartolo v0.31.0 or newer](/docs/sdks/#check-your-version), [openapi.yaml](/openapi.yaml), and a Unity 2022.3 or newer project. Generate outside the Unity project’s `Assets` directory.

```sh
bartolo sdk generate openapi.yaml --language unity \
  --package com.shelf.sdk --namespace ShelfSdk
```

The output in `sdk/unity` contains `package.json`, `Runtime/Bartolo.asmdef`, C# sources, and `.meta` files. The package depends on Unity's `com.unity.nuget.newtonsoft-json`. The separate [NuGet target](/docs/csharp/) is for .NET applications. Install only one copy of the client.

## Add it to the editor

1. Open **Window → Package Manager**.
2. Select **+ → Add package from disk** and choose `sdk/unity/package.json`. See [Unity's local package guide](https://docs.unity3d.com/2022.3/Documentation/Manual/upm-ui-local.html).
3. If your scripts use an assembly definition, add a reference to `ShelfSdk`.
4. Start the [local API](/docs/quickstart/#make-a-local-request) on the same machine as the editor.

Create `Assets/ReadShelf.cs`, attach the component to a GameObject and enter Play mode. The Console should print `The Left Hand of Darkness`.

```csharp
using System;
using UnityEngine;
using ShelfSdk;

public sealed class ReadShelf : MonoBehaviour
{
    private async void Start()
    {
        using var client = new Client();
        var token = destroyCancellationToken;
        try
        {
            var book = await client.Books.GetAsync("42", cancellationToken: token);
            if (!token.IsCancellationRequested) Debug.Log(book.Title);
        }
        catch (OperationCanceledException) when (token.IsCancellationRequested) { }
        catch (Exception error) { Debug.LogException(error); }
    }
}
```

[Unity cancels the token when the component is destroyed](https://docs.unity3d.com/2022.3/Documentation/ScriptReference/MonoBehaviour-destroyCancellationToken.html). For several calls, reuse a client and dispose it when the owner shuts down.

## Prepare a player build

Use an HTTPS URL reachable from the device. Loopback refers to the device itself. Avoid embedding private API keys in a game. Obtain short-lived user credentials from your backend.

The client uses `System.Net.Http.HttpClient` and targets native players. WebGL is unsupported. For IL2CPP or managed stripping, keep the generated models and converters available to reflection. For example, put this in the consuming project's `Assets/link.xml`, using your own assembly name.

```xml
<linker>
  <assembly fullname="ShelfSdk" preserve="all" />
</linker>
```

Bartolo’s automated tests compile the runtime with Unity’s Newtonsoft.Json assembly and run a .NET consumer. They do not launch the Unity Editor. Test the [stripped build](https://docs.unity3d.com/2022.3/Documentation/Manual/ManagedCodeStripping.html) on your target platform before shipping.

## Update the client

Set `sdk.languages.unity` in [the project file](/docs/configuration/#sdk-options). Keep the package ID, assembly name, and existing `.meta` files stable. Bartolo preserves compatible manifests and editor-owned GUIDs on regeneration. Use the same [union factories](/docs/unions/) as the C# target.
