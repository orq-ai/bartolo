//go:build integration

package sdkgen

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Use the actual UPM binary. Referencing the NuGet package here could mask
// an API or assembly-name mismatch in the Unity distribution.
func unityNewtonsoft(t *testing.T) []byte {
	t.Helper()
	const url = "https://download.packages.unity.com/com.unity.nuget.newtonsoft-json/-/com.unity.nuget.newtonsoft-json-3.2.2.tgz"
	path := filepath.Join(t.TempDir(), "newtonsoft.tgz")
	if out, err := exec.CommandContext(t.Context(), "curl", "-fsSL", "--retry", "3", "-o", path, url).CombinedOutput(); err != nil {
		t.Fatalf("Unity dependency: %v: %s", err, out)
	}
	tgz, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(tgz)) != "5db19a6ec4478ab974922d155aa32b952bc34abadaa78afc7973cf049b62db41" {
		t.Fatal("Unity package checksum mismatch")
	}
	dll, err := exec.CommandContext(t.Context(), "tar", "-xOzf", path, "package/Runtime/Newtonsoft.Json.dll").Output()
	if err != nil || len(dll) == 0 {
		t.Fatalf("Unity assembly: %v", err)
	}
	return dll
}

func (c consumer) dotnet(unityDLL []byte) {
	var refs string
	if c.lang == "unity" {
		var asm struct {
			Name                  string
			PrecompiledReferences []string
		}
		var manifest struct {
			Name         string
			Dependencies map[string]string
		}
		for path, target := range map[string]any{"Runtime/Bartolo.asmdef": &asm, "package.json": &manifest} {
			data, err := os.ReadFile(filepath.Join(c.dir, path))
			if err != nil {
				c.t.Fatal(err)
			}
			if err := json.Unmarshal(data, target); err != nil {
				c.t.Fatal(err)
			}
		}
		if manifest.Name != "com."+c.name+".sdk" || manifest.Dependencies["com.unity.nuget.newtonsoft-json"] != "3.2.2" ||
			len(asm.PrecompiledReferences) != 1 || asm.PrecompiledReferences[0] != "Newtonsoft.Json.dll" {
			c.t.Fatal("Invalid Unity package dependency or assembly definition")
		}
		c.file("Newtonsoft.Json.dll", unityDLL)
		const dependency = `<Reference Include="Newtonsoft.Json"><HintPath>../Newtonsoft.Json.dll</HintPath></Reference>`
		c.file("assembly/Unity.csproj", []byte(fmt.Sprintf(`<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>netstandard2.1</TargetFramework>
    <LangVersion>9.0</LangVersion>
    <TreatWarningsAsErrors>true</TreatWarningsAsErrors>
    <AssemblyName>%s</AssemblyName>
  </PropertyGroup>
  <ItemGroup><Compile Include="../Runtime/*.cs"/>%s</ItemGroup>
</Project>`, asm.Name, dependency)))
		refs = `<ProjectReference Include="../assembly/Unity.csproj"/>` + dependency
	} else {
		c.run("dotnet", "pack", "Sdk.csproj", "--nologo", "-o", "feed", "-warnaserror")
		// Always install the package just built, even if a public feed has
		// a package with the same name and version.
		c.file("consumer/NuGet.Config", []byte(fmt.Sprintf(`<configuration>
  <packageSources>
    <clear />
    <add key="generated" value="../feed" />
    <add key="nuget" value="https://api.nuget.org/v3/index.json" />
  </packageSources>
  <packageSourceMapping>
    <packageSource key="generated"><package pattern="%s-sdk" /></packageSource>
    <packageSource key="nuget"><package pattern="Newtonsoft.Json" /></packageSource>
  </packageSourceMapping>
</configuration>`, c.name)))
		refs = fmt.Sprintf(`<PackageReference Include="%s-sdk" Version="0.1.0"/>`, c.name)
	}
	c.file("consumer/App.csproj", []byte(fmt.Sprintf(`<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>net10.0</TargetFramework>
    <Nullable>enable</Nullable>
    <ImplicitUsings>enable</ImplicitUsings>
  </PropertyGroup>
  <ItemGroup>%s</ItemGroup>
</Project>`, refs)))
	c.copy(".cs", "consumer/Program.cs")
	// Isolate 0.1.0 artifacts from previous runs and the system package cache.
	c.run("dotnet", "restore", "consumer/App.csproj", "--packages", filepath.Join(c.dir, "packages"))
	c.run("dotnet", "run", "--no-restore", "--project", "consumer/App.csproj")
}
