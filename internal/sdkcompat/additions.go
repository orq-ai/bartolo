package sdkcompat

import (
	"fmt"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkclient"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
)

// additions maps a published service module to new members. A new subtree is
// attached at its first new group, so only existing services need a bridge.
type additions map[string]sdkclient.Service

func (c *Contract) additions(files map[string][]byte, model *sdkmodel.Model, bound routes, o sdkclient.Options) (additions, error) {
	var added []*sdkmodel.Operation
	for _, op := range model.Operations {
		if op.ForLanguage(c.Language) != nil && bound[op.Method+" "+op.Path] == nil {
			added = append(added, op)
		}
	}
	if len(added) == 0 {
		return nil, nil
	}
	part := subset(model, added)
	part.Servers, part.Timeout = model.Servers, model.Timeout
	o.ClientName = "AdditionalClient"
	native, layout, err := sdkclient.RenderWithLayout(part, o)
	if err != nil {
		return nil, err
	}
	prefix := "src/"
	if c.Language == sdkclient.Python {
		prefix += c.Package + "/"
	}
	for name, data := range native {
		// The root py.typed marker already covers the additional subpackage.
		if rel, ok := strings.CutPrefix(name, prefix); ok && rel != "py.typed" {
			files[prefix+"additional/"+rel] = data
		}
	}
	return c.bridges(layout)
}

func (c *Contract) bridges(layout []sdkclient.Service) (additions, error) {
	published := map[string]service{}
	for _, s := range c.Services {
		published[strings.Join(s.Group, ".")] = s
	}
	out := additions{}
	for _, ext := range layout {
		s, found := published[strings.Join(ext.Path, ".")]
		if !found {
			continue
		}
		groups := map[string]bool{}
		for _, child := range s.Children {
			groups[child.Name] = true
		}
		taken := map[string]bool{
			"sdk_configuration": true, "dynamic_import": true,
		}
		for _, m := range s.Methods {
			taken[m.Name] = true
			if c.Language == sdkclient.Python {
				taken[m.Name+"_async"] = true
			}
		}
		var children []string
		for _, name := range ext.Children {
			if taken[name] {
				return nil, fmt.Errorf("new group conflicts with %s.%s, choose another x-sdk-group", s.Name, name)
			}
			if !groups[name] {
				children = append(children, name)
			}
		}
		for _, name := range ext.Methods {
			if taken[name] || groups[name] {
				return nil, fmt.Errorf("new operation conflicts with %s.%s, choose another x-sdk-name", s.Name, name)
			}
		}
		ext.Children = children
		if len(children)+len(ext.Methods) > 0 {
			out[s.Module] = ext
		}
	}
	return out, nil
}
