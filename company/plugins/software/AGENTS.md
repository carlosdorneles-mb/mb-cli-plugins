# AGENTS.md

Guia para agentes de IA que mexem no plugin `software`. As regras do repositório estão no [`AGENTS.md` da raiz](../../../AGENTS.md) e valem aqui também. Este arquivo traz só o que é próprio do plugin.

O comportamento para quem usa está no [`README.md`](README.md), e como mexer no catálogo, no [`catalog/README.md`](catalog/README.md), e as decisões do código, no [`DEVELOPMENT.md`](DEVELOPMENT.md). Na dúvida sobre uma regra, consulte essas páginas.

## Visão geral

Plugin em Go que instala, atualiza e remove softwares homologados. O `mb` roda `run/<comando>.sh`, que executa `bin/software-<os>-<arch>`. O binário lê `catalog/<pasta>/*.yaml` a cada execução: mudança em YAML não pede compilação, mudança em Go pede.

```
main.go              monta o Service e o Env, despacha o comando e decide o código de saída
internal/commands/   um arquivo por comando: argumentos, flags, perguntas e texto da saída
internal/installer/  instalar, atualizar, remover e reconhecer cópias de fora; não pergunta nem imprime
internal/catalog/    formato dos YAMLs, validação, versão recomendada por máquina, companions e setup
internal/store/      pastas, links, trava e state.json
internal/fetch/      download por https com sha256
internal/extract/    tar.gz, zip, .deb e .dmg; todo arquivo é tratado como hostil
internal/verify/     confere a versão do que foi baixado e roda processos
internal/mbkit/      perguntas, senha do sudo e log pelo mbkit
internal/live/       linha de progresso no terminal
tools/cataloghash/   sha256 de um download, para o catálogo
```

## Comandos

| Comando | Onde | O que faz |
|---|---|---|
| `gofmt -l . && go vet ./... && go test -race ./...` | plugin | Formato, análise e testes |
| `make catalog-check` | plugin | Valida todos os YAMLs do catálogo |
| `make catalog-hash URL=<url>` | plugin | Imprime o `sha256` de um download |
| `make catalog-outdated` | plugin ou raiz | Compara o catálogo com a versão mais nova de cada fabricante. Usa a rede |
| `make catalog-update [NAME=<software>]` | plugin ou raiz | Troca a versão no YAML, com o hash conferido; sem `NAME`, de todos os desatualizados. Usa a rede |
| `make build` | raiz | Compila o binário desta máquina. Rode depois de mudar Go |
| `make validate` | raiz | Confere o manifest e a versão do plugin |

Antes de dar a tarefa como pronta, rode todos, menos os que usam a rede (`catalog-hash`, `catalog-outdated` e `catalog-update`).

## Testar sem mexer na máquina

O plugin instala software de verdade e usa `sudo`. Nunca teste contra o `HOME` nem o estado da pessoa. Use pastas temporárias e um `sudo` falso no começo do `PATH`:

```sh
T="$(mktemp -d)"; mkdir "$T/fake"
printf '#!/bin/sh\necho "$@" >> "%s/calls"\n' "$T" > "$T/fake/sudo"; chmod +x "$T/fake/sudo"
HOME="$T" PATH="$T/fake:$PATH" MB_PLUGIN_DIR="$PWD" MB_PLUGIN_DATA="$T/data" \
  MB_LOG_FILE="$T/mb.log" MB_NO_INTERACTIVE=1 MB_FLAG_YES=1 bin/software-linux-amd64 install jq
```

- As flags do `mb` chegam como `MB_FLAG_<NOME>`; o `--yes` do `remove` chega como `MB_YES`.
- Perguntas e a linha de progresso só aparecem em terminal: para conferi-las, use um pseudoterminal.
- Os testes usam servidor, executor de comandos e pastas falsos. Um teste novo não acessa a rede nem roda `apt-get`, `brew` ou `sudo`.
- Diga no relatório o que não foi testado, como macOS ou `sudo` real.

## Regras do código

- **Perguntas antes da primeira mudança.** Cancelar uma delas não instala nem remove nada. A exceção é o `update <software>`, em que a pergunta de `setup` vem logo antes de cada complemento e dele. O que precisa de `sudo` é listado antes de tudo, e a senha vem depois das perguntas (`internal/commands/sudo.go`).
- **Só o download é paralelo** (`internal/installer/prefetch.go`). Instalar e remover é um por vez: o `apt`, o `dpkg` e o `state.json` têm trava. `Progress` é chamado de várias goroutines; perguntas, resultados e `Log`, só da principal.
- **Nada roda como root sem `sha256`.** O arquivo baixado antes é conferido de novo na hora de instalar. Só o `apt-get`, o `dpkg` e o `installer` recebem `sudo`, com caminho absoluto do arquivo já conferido.
- **O que é da pessoa fica.** O plugin não sobrescreve link, pasta, app ou atalho sem registro no estado. Pacote que já estava na máquina (`Preexisting`) é atualizado com `--no-remove`, e o `remove` só esquece o registro. A exceção é o comando solto em `~/.local/bin` (`internal/installer/loose.go`): arquivo comum, com nome de comando do catálogo e versão legível, é assumido, trocado e removido como do plugin. Link só entra nessa regra quando aponta para a pasta `versions_dir` do catálogo (`internal/installer/shared.go`), que o instalador oficial também usa: ali o link diz a versão ativa, as versões que o plugin não instalou só saem no `remove`, e nada além de arquivo com nome de versão é apagado. Apagar os originais pede confirmação com os caminhos.
- **Versão revogada nunca passa por em dia**, nem ao registrar uma cópia de fora.
- **O estado é gravado por último e sob a trava** (`Layout.Lock`). Campo novo no `state.json` é opcional, para o arquivo antigo continuar lendo.
- **Texto de fora** (saída de programa, nome de pacote) passa por `oneLine` antes de ir para mensagem.
- **Códigos de saída:** `0`, `1` (falha ou resposta não) e `130` (pergunta cancelada ou <kbd>Ctrl</kbd>+<kbd>C</kbd>). Nunca `2`, `126` nem `127`.
- **Resultado em stdout; log, progresso e perguntas em stderr.** O `list --json` e o `info --json` são contrato: acrescente campos, nunca renomeie nem remova.
- **`list` e `info` não gravam nada.** O manifest os declara `read_only`, e agentes de IA os rodam com base nisso. Registrar uma cópia de fora é do `install` e do `update` (`internal/commands/readonly_test.go` confere).
- **Cor só acrescenta estilo:** o texto sem cor diz a mesma coisa.
- **Sem terminal nunca espera resposta:** siga o padrão seguro ou falhe dizendo a flag que resolve.

## Catálogo

- Só downloads oficiais, por `https` e com a versão no endereço. Confira o `sha256` com o que o fabricante publica; o hash do seu próprio download não basta.
- Os YAMLs passam por homologação. Não acrescente software nem troque versão sem pedido.
- `setup` roda comandos na máquina das pessoas, inclusive sem pergunta (`--yes`, sem terminal ou `ask: false`): o mínimo necessário, com `after_remove` para desfazer o que criou.
- Campo novo no formato: struct e validação em `internal/catalog`, teste, e a tabela de [Formato do catálogo](catalog/FORMAT.md).

## Documentação

Atualize na mesma mudança o arquivo de quem precisa saber:

| Arquivo | Para quem | O que vai nele |
|---|---|---|
| `README.md` | Quem usa: é o que `mb plugins docs software` mostra | Comando, flag, estado do `list`, JSON e limite que afeta quem usa |
| `catalog/README.md` | Quem mantém o catálogo | Passo a passo: adicionar, atualizar e revogar |
| `catalog/FORMAT.md` | Quem mantém o catálogo | Campos do YAML e as regras deles |
| `DEVELOPMENT.md` | Quem mexe no código | Compilação, arquivos internos e decisões de segurança |

O `README.md` não leva campo do YAML, detalhe de implementação nem link relativo para os outros arquivos: no terminal, ele não abre.
