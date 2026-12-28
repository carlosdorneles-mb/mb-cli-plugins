# mb-cli-plugins

Marketplaces de plugins do `mb`, um por público:

| Marketplace | Pasta | Para quem | Plugins |
|---|---|---|---|
| `mb` | `company/` | Toda a empresa | `software` |
| `mb-dev` | `dev/` | Quem desenvolve | `vault` |

Cada plugin é uma pasta em `<marketplace>/plugins/` com um `manifest.yaml` e os executáveis que ele declara. O `marketplace.yaml` de cada pasta lista os plugins dela. A separação é por público, não por acesso: quem lê o repositório vê os dois.

## Adicionar no `mb`

```sh
mb plugins marketplace add <git deste repositório> --path company   # toda a empresa
mb plugins marketplace add <git deste repositório> --path dev       # também, para quem desenvolve
```

Sem `--path`, o `mb` pergunta qual dos dois.

O guia completo para escrever plugins está na documentação do `mb`, na área "Criar plugins e scripts". As páginas citadas aqui são de lá.

## Estrutura

| Caminho | O que é |
|---|---|
| `company/marketplace.yaml` | Marketplace `mb` e a lista de plugins dele |
| `dev/marketplace.yaml` | Marketplace `mb-dev` e a lista de plugins dele |
| `plugins/hello/` | Exemplo em sh: argumento, flags, segredo, autocompletar e `mbkit log` |
| `plugins/hellogo/` | Exemplo em Go: o mesmo plugin compilado, com `Makefile` de release |
| `company/plugins/software/` | Instala e atualiza os softwares aprovados; o catálogo fica em `company/plugins/software/catalog/` |
| `dev/plugins/vault/` | Guarda variáveis de ambiente por projeto e as carrega no `mb run "<comando>"` |
| `.github/install-mb.sh` | Instala o `mb` e o `mbkit` no runner do CI |
| `Makefile` | Atalhos: `make new`, `make dev`, `make unlink`, `make validate`, `make tags`, `make release` (`make` sozinho lista todos) |

O `hello` e o `hellogo` têm `hidden: true`: instalam e rodam, mas não aparecem no `mb --help`. Para começar um plugin novo, use o `make new` (abaixo).

## Criar um plugin

```sh
make new NAME=<nome> IN=<company|dev> TEMPLATE=<sh|python|node|go>   # o mb pergunta o que faltar
```

É o `mb plugins new <nome> --dir . --path <company|dev>`: pergunta o que o plugin faz, cria `<company|dev>/plugins/<nome>/` a partir do modelo da linguagem e acrescenta o plugin ao `marketplace.yaml` da pasta. O nome do plugin é único no repositório inteiro, porque as tags são comuns aos dois marketplaces. Exige o `mb` instalado; os modelos vêm embutidos nele. O plugin nasce na versão `0.1.0`, com um comando `hello` que mostra argumento, flag, autocompletar e `mbkit log`.

Depois:

1. Edite o `manifest.yaml` (comandos, flags, `description`) e o código.
2. Escreva o `README.md` do plugin: é o que `mb plugins docs <nome>` mostra, e o modelo gerado tem um texto para trocar.
3. Rode `make validate`.
4. Escolha a linguagem pelo público: binário Go para um plugin que muita gente vai instalar, sh para uma tarefa simples (página "Escrever plugins", seção "Qual linguagem usar"). Python e Node já saem com `requires` do interpretador.

Se você deixou a descrição em branco, ela sai como `Plugin <nome>` no `manifest.yaml` e no `marketplace.yaml`: troque nos dois por uma frase de verdade.

## Desenvolver

Vincule o clone: os plugins rodam direto da pasta de trabalho, sem tag e sem instalar.

```sh
make dev               # compila os plugins em Go para esta máquina e vincula os dois marketplaces
mb hello greet ana
mb hellogo greet ana
```

O `mb` relê os manifests a cada execução: uma flag ou um comando novo aparece no comando seguinte, sem repetir o `make dev`. Só um plugin em Go pede `make build` de novo depois de mudar o código, porque o vínculo roda o binário de `bin/`.

| Alvo | O que faz |
|---|---|
| `make dev` | O mesmo que `make link` |
| `make build` | Compila os plugins com `Makefile` só para esta máquina (o `make release` compila as quatro plataformas) |
| `make link` | `make build` e `mb plugins marketplace link` em `company` e `dev`; se um já está vinculado, desfaz o vínculo e vincula de novo |
| `make status` | `mb plugins list`: cada plugin aparece como `linked` ou com a versão instalada |
| `make unlink` | Desfaz os vínculos, com o nome de cada `marketplace.yaml`; os plugins instalados continuam |

Com o `mb` fora do `PATH`, aponte o binário: `make dev MB=~/Projects/mb-cli/bin/mb`. Detalhes na página "Modo de desenvolvedor".

## Validar

```sh
make validate
```

É o mesmo `mb plugins validate --marketplace .` que o CI roda no PR. Ele falha se a pasta de um plugin mudou desde a última tag sem subir o `version` do manifest.

## Publicar

Publicar uma versão é criar a tag `<nome>/v<versão>` (por exemplo `hello/v0.1.0`). Quem cria a tag é só o CI, depois do merge na `main`:

1. Altere o plugin e suba o `version` no manifest.
2. `make validate` sem problema.
3. Abra o PR. O CI valida de novo.
4. Depois do merge, o CI lista as tags que faltam (`make tags`), compila os plugins com `Makefile` num commit fora da `main` e empurra só as tags.

Nunca apague nem recrie uma tag publicada: corrigiu algo, publique a próxima versão. O fluxo e o workflow de CI completo estão na página "Publicação".

## Segurança

Plugin roda sem sandbox, com as permissões de quem o instala. O `mb` garante que roda exatamente o que a tag publicou, mas não confere quem criou a tag. Por isso este repositório precisa:

- da `main` protegida, com PR obrigatório, aprovação de alguém além do autor e o job de validação como checagem obrigatória;
- de um ruleset de tags `*/v*` que restringe criação, atualização e exclusão, com bypass só para a identidade do job de release do CI.

Veja a seção "Segurança da publicação" da página "Publicação".

## CI

O workflow `.github/workflows/plugins.yml` segue o da página "Publicação" (seção "Workflow de CI do marketplace"), com uma diferença: o `actions/setup-go` roda nos dois jobs, porque hoje o `.github/install-mb.sh` compila o `mb` do código-fonte. Configure no repositório:

| Nome | Tipo | Valor |
|---|---|---|
| `MB_CLI_READ_TOKEN` | secret | Token com leitura no repositório do `mb`, que é privado |
| `MB_CLI_REF` | variável | Tag do `mb` que o CI compila, como `v0.3.0` |
