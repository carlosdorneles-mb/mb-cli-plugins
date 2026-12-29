# AGENTS.md

Guia para agentes de IA (Claude Code, Codex, Cursor etc.) que trabalham neste repositório.
O `CLAUDE.md` importa este arquivo: esta é a única fonte de verdade.

## Visão geral

Marketplaces de plugins do `mb`, o CLI da empresa, um por público: `company/` (nome `mb`, toda a empresa) e `dev/` (nome `mb-dev`, quem desenvolve). Cada plugin é uma pasta em `<marketplace>/plugins/<nome>/` com um `manifest.yaml` e os executáveis que ele declara. O `marketplace.yaml` de cada pasta dá o nome do marketplace e lista os plugins.

- Plugin novo vai no marketplace do público dele. Plugin que serve à empresa toda fica só em `company/`, mesmo que devs também o usem.
- O nome do plugin é único no repositório: as tags `<nome>/v*` são comuns aos dois marketplaces.
- Não mude o `name` de um marketplace nem passe um plugin de um para o outro sem pedido explícito: a identidade é `<marketplace>/<plugin>`, e o `MB_PLUGIN_DATA` de quem já usa fica no nome antigo.

Este repositório não tem o código do `mb`. As regras do manifest, do contrato de execução e da publicação estão na documentação do `mb`, na área "Criar plugins e scripts": `manifest`, `marketplace`, `communication` (ambiente e códigos de saída), `secrets`, `completion`, `versions`, `publishing` e `developer-mode`. Na dúvida sobre uma regra, consulte a página, não este arquivo.

O README traz o passo a passo para pessoas. Este arquivo traz o que um agente precisa para não quebrar nada.

## AGENTS.md do plugin

Um plugin pode ter o próprio `<marketplace>/plugins/<nome>/AGENTS.md`, com a arquitetura, os comandos e as regras só dele. **Antes de ler ou mudar qualquer arquivo de um plugin, confira se esse arquivo existe e leia-o inteiro**, mesmo que a ferramenta não o carregue sozinha. As regras daqui continuam valendo.

Ao criar um:

- Não repita as regras deste arquivo: escreva só o que é próprio do plugin.
- Ponha ao lado um `CLAUDE.md` com a linha `@AGENTS.md`, para o Claude Code carregá-lo ao abrir a pasta.

## Comandos

Todos chamam o `mb` do `PATH`; `MB=<caminho>` aponta outro binário (`make dev MB=~/Projects/mb-cli/bin/mb`).

| Alvo | O que faz |
|---|---|
| `make` ou `make help` | Lista os alvos, agrupados. Alvo novo leva `## descrição` na linha do alvo; `##@ Grupo` abre um grupo |
| `make new NAME=<nome> [IN=company\|dev] [TEMPLATE=sh\|python\|node\|go]` | `mb plugins new <nome> --dir . --path <IN>`: cria `<IN>/plugins/<nome>/`, já com `AGENTS.md` e `CLAUDE.md`, e acrescenta o plugin ao `marketplace.yaml` dela. Sem terminal, `IN` e `TEMPLATE` são obrigatórios e a descrição sai genérica |
| `make dev` | O mesmo que `make link` |
| `make build` | Compila os plugins com `Makefile` só para esta máquina |
| `make link` / `make unlink` | Compila (`make build`) e vincula `company` e `dev` (`mb plugins marketplace link <pasta>`), refazendo o vínculo que já existir; ou desfaz os vínculos |
| `make status` | `mb plugins list` |
| `make validate` | `mb plugins validate --marketplace .`, o mesmo do CI no PR |
| `make tags` | Tags que o próximo release criaria (`--print-tags`) |
| `make release` | Compila os plugins com `Makefile` para as quatro plataformas |

Antes de dar uma tarefa como pronta, rode `make validate`. Se mexeu num plugin, rode também `make dev` e o comando dele (`mb <plugin> <comando> --help` e uma execução de verdade).

## Regras do plugin

- **A versão sobe a cada mudança.** Mudou qualquer arquivo da pasta do plugin desde a última tag `<nome>/v*`, suba o `version` do `manifest.yaml` (semver, sem `v`). O `make validate` falha sem isso. Só os binários das chaves `<os>/<arch>` do `run` ficam fora da comparação.
- **Tag é só do CI.** Nunca crie, mova, apague nem empurre tag `<nome>/v<versão>`. O job de release cria depois do merge na `main`. Uma tag publicada é imutável: corrigiu algo, publique a próxima versão.
- **Plugin em Go:** o `run` aponta um binário por plataforma (`bin/<nome>-<os>-<arch>`), e o `.gitignore` do plugin ignora `bin/`. Os binários entram só no commit da tag, que o CI cria fora da `main`. Nunca commite `bin/` de plugin Go na `main`.
- **Nunca ignore `bin/` na raiz:** nos plugins sh, Python e Node, o `bin/` guarda o executável, que vai para o repositório.
- **Só vai o que está commitado.** O `install` exporta a pasta do plugin do commit da tag, sem `.git`. Arquivo ignorado ou sem commit roda no vínculo (`make dev`), mas não chega a quem instala.
- **Texto do manifest em inglês e em ASCII.** `short` começa com maiúscula e não tem ponto final; `description` de argumento e de flag começa com minúscula e não tem ponto final. Nomes seguem `^[a-z][a-z0-9-]*$`. O `validate` confere.
- **Descreva todo argumento e toda flag** (`description`): é o que a ajuda mostra e o que um agente de IA lê no `mb plugins info --json`. O `validate` avisa quando falta.
- **`read_only: true` em comando que só consulta,** com qualquer argumento ou flag. Gravar estado que muda o que outro comando faz não é só consulta. O `mb` não confere a marca: prove com um teste. Quem apaga ou muda algo importante leva `destructive: true`. A página `manifest` traz a regra completa.
- **Avalie o `mcp: true` em todo comando novo ou alterado,** pela seção [Liberar um comando para clientes de IA](#liberar-um-comando-para-clientes-de-ia), e diga na resposta final o que decidiu e por quê.
- **Grupos na ajuda:** um nível com mais de 8 comandos visíveis declara `groups` e põe `group` em cada comando. Até 8, agrupe só quando os comandos servem a tarefas bem distintas.
- **Segredo por flag `type: secret`**, nunca em argumento, variável fixa ou arquivo do repositório. O plugin lê o valor como a página `secrets` descreve.
- **Ambiente:** o plugin recebe argumentos posicionais, flags em `MB_FLAG_<NOME>` e o contexto em `MB_*`. Não há variável com o nome do comando chamado: em Go, cada comando folha tem o próprio executável.
- **Documentação do plugin** é o `README.md` da pasta: é o que `mb plugins docs <nome>` mostra. Plugin novo troca o texto do modelo e o `description` genérico (`Plugin <nome>`) do `manifest.yaml` e do `marketplace.yaml`.
- **O `README.md` do plugin só tem o que o usuário final precisa** para rodar um comando ou resolver um erro. Limitação que ele percebe fica, contada pelo efeito, sem detalhe de implementação. O resto vai em outro `.md` da pasta do plugin: compilação, testes e decisões do código no `DEVELOPMENT.md`; formato e manutenção de arquivos de dados no `README.md` da pasta deles; regras para agentes no `AGENTS.md`. Não ponha no README link relativo para esses arquivos: ele não abre no terminal. Exemplo: `company/plugins/software/`.
- **Exemplos:** `hello` (sh) e `hellogo` (Go) são modelos. Mudanças neles seguem as mesmas regras de versão.

## Liberar um comando para clientes de IA

`mcp: true` deixa um cliente de IA, como o Claude Desktop, chamar o comando pelo `mb mcp`. O que o comando imprime sai da máquina e vai para o provedor do modelo. Avalie cada comando ao criar um plugin e ao mudar um comando, nesta ordem:

1. **Só consulta?** O campo exige `run`, `read_only: true` e `json: true`. Comando que cria, muda, apaga ou abre algo fica de fora.
2. **A saída pode sair da máquina, com qualquer argumento ou flag?** Se alguma combinação pode trazer dado pessoal de cliente, segredo ou token, não libere.
3. **Quem garante isso é o código, e não um palpite?** Máscara que adivinha o que é segredo, pelo nome ou pelo formato, serve para a tela e não basta aqui.
4. **Funciona sem terminal e fora da pasta de um projeto?** O Claude Desktop não abre numa pasta de projeto. Se o comando depende dela, diga isso no `README.md` do plugin.
5. **Ajuda alguém que conversa com um assistente?** Se não ajuda, não libere.

- **Passou em tudo:** ponha `mcp: true` e um teste que prove que a saída não traz o que o item 2 proíbe.
- **Só o item 2 ou o 3 falhou, e a consulta seria útil:** proponha um comando à parte, que devolva só o que pode sair. Exemplo: os nomes das variáveis, sem os valores.
- **Na dúvida:** deixe sem o campo e pergunte. Um comando sem `mcp` não aparece para o cliente, e liberá-lo depois não quebra nada.

As regras do campo estão na página `manifest`, seção `mcp`.

## Idioma

- Texto que o `mb` mostra (manifest: `short`, `long`, `description`, `example`) e saída dos plugins: inglês.
- `README.md` da raiz e dos plugins: pt-BR.
- Código, comentários (só o porquê), commits, títulos de PR, nomes de branch, arquivo e pasta: inglês.

## CI

`.github/workflows/plugins.yml` segue o workflow da página `publishing` (seção "Workflow de CI do marketplace"). No PR, valida; no push na `main`, valida, compila os plugins com `Makefile` num commit destacado e empurra só as tags. `.github/install-mb.sh` compila o `mb` de uma tag fixa (`MB_CLI_REF`), porque o repositório do `mb` ainda não publica binários.

Mudança no workflow ou no `install-mb.sh` muda quem publica e o que é publicado: só com pedido explícito, e alinhada com a página `publishing`.

## Não faça

- Não crie, mova nem apague tags.
- Não commite `bin/` de plugin Go na `main`.
- Não coloque segredos, tokens ou URLs internas em manifest, código, README ou teste.
- Não commite nem empurre sem pedido explícito.
