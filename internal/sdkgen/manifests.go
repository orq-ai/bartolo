package sdkgen

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

func isManifest(name string) bool {
	switch name {
	case "pubspec.yaml", "mix.exs", "composer.json", "pom.xml", "Sdk.csproj", "Runtime/Bartolo.asmdef", "Package.swift":
		return true
	}
	return false
}

// Preserve application-owned package metadata and dependencies. Read only
// literal identity fields. In particular, never execute a Swift manifest.
func (p *Plan) checkManifest(name string, data []byte) error {
	var pkg, namespace string
	switch name {
	case "composer.json", "Runtime/Bartolo.asmdef":
		var doc struct{ Name string }
		if err := json.Unmarshal(data, &doc); err != nil {
			return err
		}
		if name == "Runtime/Bartolo.asmdef" {
			pkg, namespace = p.module, doc.Name
		} else {
			pkg, namespace = doc.Name, p.namespace
		}
	case "pom.xml":
		var doc struct {
			Artifact string `xml:"artifactId"`
			Group    string `xml:"groupId"`
		}
		if err := xml.Unmarshal(data, &doc); err != nil {
			return err
		}
		pkg, namespace = doc.Artifact, doc.Group
	case "Sdk.csproj":
		var doc struct {
			Package   string `xml:"PropertyGroup>PackageId"`
			Namespace string `xml:"PropertyGroup>RootNamespace"`
		}
		if err := xml.Unmarshal(data, &doc); err != nil {
			return err
		}
		pkg, namespace = doc.Package, doc.Namespace
	case "pubspec.yaml":
		var doc struct {
			Name         string
			Dependencies map[string]any
		}
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return err
		}
		for _, dep := range []string{"http", "http_parser"} {
			if _, ok := doc.Dependencies[dep]; !ok {
				return fmt.Errorf("pubspec.yaml requires the %s package", dep)
			}
		}
		pkg = doc.Name
	case "mix.exs":
		if m := mixProject.FindSubmatch(data); m != nil {
			namespace = string(m[1])
		}
		if m := mixApp.FindSubmatch(data); m != nil {
			pkg = string(m[1])
		}
	case "Package.swift":
		if m := swiftPackage.FindSubmatch(data); m != nil {
			pkg = string(m[1])
		}
		if m := swiftTarget.FindSubmatch(data); m != nil {
			namespace = string(m[1])
		}
	}
	if strings.TrimSpace(pkg) != p.module || strings.TrimSpace(namespace) != p.namespace {
		return fmt.Errorf("existing package identity (%q, %q) differs from configured package (%q, %q)", pkg, namespace, p.module, p.namespace)
	}
	return nil
}

var (
	mixProject   = regexp.MustCompile(`(?m)^\s*defmodule\s+([A-Za-z_][\w.]*)\.MixProject\s+do\b`)
	mixApp       = regexp.MustCompile(`\bapp:\s*:([a-z][a-z_0-9]*)\b`)
	swiftPackage = regexp.MustCompile(`\bPackage\s*\(\s*name\s*:\s*"([^"]+)"`)
	swiftTarget  = regexp.MustCompile(`\.target\s*\(\s*name\s*:\s*"([^"]+)"`)
)
