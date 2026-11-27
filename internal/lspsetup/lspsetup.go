// Package lspsetup is the catalog behind the guided setup of language
// servers: the common languages with the registration that serves each, and
// the detection of which executables are on PATH. It runs nothing: detection
// only looks programs up.
package lspsetup

import (
	"github.com/scolastico-dev/one-man-office/internal/api"
)

type language struct {
	id, name, command, install string
	args                       []string
	files                      []api.LSPFileSelector
}

func sel(pairs ...string) []api.LSPFileSelector {
	out := make([]api.LSPFileSelector, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, api.LSPFileSelector{Pattern: pairs[i], LanguageID: pairs[i+1]})
	}
	return out
}

var languages = []language{
	{"go", "Go", "gopls", "go install golang.org/x/tools/gopls@latest", nil, sel("*.go", "go", "go.mod", "go.mod", "go.sum", "go.sum")},
	{"typescript", "TypeScript and JavaScript", "typescript-language-server", "npm install -g typescript typescript-language-server", []string{"--stdio"},
		sel("*.ts", "typescript", "*.tsx", "typescriptreact", "*.js", "javascript", "*.jsx", "javascriptreact", "*.mjs", "javascript", "*.cjs", "javascript")},
	{"python", "Python", "pyright-langserver", "npm install -g pyright", []string{"--stdio"}, sel("*.py", "python", "*.pyi", "python")},
	{"rust", "Rust", "rust-analyzer", "rustup component add rust-analyzer", nil, sel("*.rs", "rust")},
	{"c-cpp", "C and C++", "clangd", "Install clangd from your package manager (LLVM)", nil,
		sel("*.c", "c", "*.h", "c", "*.cc", "cpp", "*.cpp", "cpp", "*.cxx", "cpp", "*.hpp", "cpp", "*.hh", "cpp")},
	{"java", "Java", "jdtls", "Install Eclipse JDT Language Server (jdtls) from your package manager", nil, sel("*.java", "java")},
	{"csharp", "C#", "csharp-ls", "dotnet tool install --global csharp-ls", nil, sel("*.cs", "csharp")},
	{"php", "PHP", "intelephense", "npm install -g intelephense", []string{"--stdio"}, sel("*.php", "php")},
	{"ruby", "Ruby", "solargraph", "gem install solargraph", []string{"stdio"}, sel("*.rb", "ruby", "Gemfile", "ruby", "Rakefile", "ruby")},
	{"lua", "Lua", "lua-language-server", "Install lua-language-server from your package manager", nil, sel("*.lua", "lua")},
	{"bash", "Shell scripts", "bash-language-server", "npm install -g bash-language-server", []string{"start"}, sel("*.sh", "shellscript", "*.bash", "shellscript")},
	{"yaml", "YAML", "yaml-language-server", "npm install -g yaml-language-server", []string{"--stdio"}, sel("*.yaml", "yaml", "*.yml", "yaml")},
	{"json", "JSON", "vscode-json-language-server", "npm install -g vscode-langservers-extracted", []string{"--stdio"}, sel("*.json", "json", "*.jsonc", "jsonc")},
	{"html", "HTML", "vscode-html-language-server", "npm install -g vscode-langservers-extracted", []string{"--stdio"}, sel("*.html", "html", "*.htm", "html")},
	{"css", "CSS", "vscode-css-language-server", "npm install -g vscode-langservers-extracted", []string{"--stdio"}, sel("*.css", "css", "*.scss", "scss", "*.less", "less")},
	{"vue", "Vue", "vue-language-server", "npm install -g @vue/language-server", []string{"--stdio"}, sel("*.vue", "vue")},
	{"kotlin", "Kotlin", "kotlin-language-server", "Install kotlin-language-server from your package manager", nil, sel("*.kt", "kotlin", "*.kts", "kotlin")},
	{"zig", "Zig", "zls", "Install zls from your package manager", nil, sel("*.zig", "zig")},
	{"markdown", "Markdown", "marksman", "Install marksman from your package manager", []string{"server"}, sel("*.md", "markdown")},
}

// Catalog lists the common languages. Each Server is a complete, valid
// registration that is not enabled yet; Detected and Path are not set.
func Catalog() []api.LSPCatalogLanguage {
	out := make([]api.LSPCatalogLanguage, 0, len(languages))
	for _, l := range languages {
		out = append(out, api.LSPCatalogLanguage{
			ID: l.id, Name: l.name, Install: l.install,
			Server: api.LSPServer{
				Name: l.id, Command: l.command, Args: append([]string{}, l.args...), Env: map[string]string{},
				Files:                 append([]api.LSPFileSelector{}, l.files...),
				InitializationOptions: map[string]any{}, Configuration: map[string]any{},
			},
		})
	}
	return out
}

// Detect fills Detected and Path of the catalog through lookPath, which is
// exec.LookPath on the real PATH. A program is only looked up, never run.
func Detect(lookPath func(string) (string, error)) []api.LSPCatalogLanguage {
	out := Catalog()
	for i := range out {
		if p, err := lookPath(out[i].Server.Command); err == nil {
			out[i].Detected = true
			out[i].Path = p
		}
	}
	return out
}
