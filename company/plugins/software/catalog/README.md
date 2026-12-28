# Catálogo de softwares

Cada arquivo `<pasta>/<software>.yaml` daqui é um software que o `mb software install` oferece. O plugin só lê `*.yaml`: os `.md` não entram no catálogo.

> O catálogo inicial é uma proposta, pendente de aprovação de quem homologa. Troque ou apague os itens antes de divulgar o plugin.

Aqui está o passo a passo de manutenção. A tabela completa de campos fica em [Formato do catálogo](FORMAT.md).

| Quero | Vá para |
|---|---|
| Saber quais softwares têm versão nova | [Procurar versões novas](#procurar-versões-novas) |
| Publicar uma versão nova de um software que já existe | [Atualizar a versão](#atualizar-a-versão) |
| Incluir um software | [Adicionar um software](#adicionar-um-software) |
| Tirar uma versão ou um software | [Revogar ou remover](#revogar-ou-remover) |
| Saber o que cada campo do YAML faz | [Formato do catálogo](FORMAT.md) |
| Limitar um software a um sistema | [Só para Linux ou só para macOS](#só-para-linux-ou-só-para-macos) |
| Limitar uma versão a certos Ubuntu ou macOS | [Só para algumas versões do Ubuntu ou do macOS](#só-para-algumas-versões-do-ubuntu-ou-do-macos) |
| Achar o hash oficial | [Onde conferir o hash](#onde-conferir-o-hash) |

Os comandos `make` abaixo rodam na raiz do repositório, salvo indicação.

## Pastas

As pastas existem só para achar os arquivos: não aparecem em nenhum comando, e mover um arquivo de pasta não muda nada para quem já instalou.

| Pasta | O que vai nela |
|---|---|
| `ai/` | Assistentes de IA |
| `api/` | Clientes e simuladores de API |
| `containers/` | Docker, Podman e o que eles usam |
| `databases/` | Clientes de banco de dados |
| `editors/` | Editores e IDEs |
| `languages/` | Versões e pacotes de linguagens |
| `utilities/` | O que não cabe nas outras |

O nome do software é único no catálogo todo, mesmo em pastas diferentes. Só vale um nível de pasta: um YAML mais fundo é erro. Para criar uma pasta, basta pôr um arquivo nela e acrescentar a linha nesta tabela.

## Procurar versões novas

```sh
make catalog-outdated
```

O comando compara a versão do catálogo com a mais nova de cada fabricante. Ele só lê: não muda nenhum arquivo. O que pede atenção vem primeiro:

| `STATUS` | O que fazer |
|---|---|
| `outdated` | Há versão nova. Siga [Atualizar a versão](#atualizar-a-versão). |
| `failed` | A fonte não respondeu, e o motivo está no fim. Rode de novo; o comando sai com erro. |
| `check by hand` | O comando não sabe consultar esse fabricante. Veja no site dele. Hoje nenhum software está assim, e um teste avisa se um novo ficar. |
| `newer than published` | O catálogo está à frente da fonte. Confira se o fabricante retirou a versão. |
| `ok` | Está na versão mais nova. |

Um software que vem de lugares diferentes em cada sistema tem uma linha por fonte: o `docker-cli` tem a do apt e a do brew.

De onde vem a versão mais nova:

- **GitHub, brew e PyPI:** o comando descobre pela `url`, pela `formula` e pelo `package` do YAML. No GitHub, vale o release marcado como `latest`, então pré-lançamento não conta.
- **Pacotes do Ubuntu (`launchpad.net`):** consulta o Launchpad, uma linha por Ubuntu. Conta o que está em `Release`, `Security` e `Updates`.
- **`claude-code`, `jetbrains-toolbox`, `postman`, `psql` (macOS) e `vscode`:** consulta o endereço do próprio fabricante.
- **`docker-desktop` e `mysql` (macOS):** consulta o brew, que acompanha os dois. A Docker só publica para programas uma versão intermediária, e a MySQL só tem a página de download.
- **`.deb` do repositório do fabricante:** declare `upstream`, no software:

  ```yaml
  upstream:
    apt: https://download.docker.com/linux/ubuntu/dists/resolute/stable/binary-amd64/Packages
    package: docker-ce-cli
  ```

  Com uma versão por Ubuntu, use o índice do Ubuntu da versão `recommended`. Só ela é comparada.
- **Outro fabricante:** acrescente a consulta dele em `tools/catalogversions/vendors.go`.

## Atualizar a versão

```sh
make catalog-update            # todos os desatualizados
make catalog-update NAME=jq    # só um
```

Sem `NAME`, ele mostra a tabela do `catalog-outdated` e atualiza um software por vez. Se um não puder ser atualizado, os outros seguem; o motivo aparece no fim, e o comando sai com erro. Pode levar vários minutos: alguns softwares passam de 1 GB de downloads. Uma linha mostra o andamento: quais fabricantes faltam responder, quantos MB já desceram e há quanto tempo.

O comando põe a versão mais nova no lugar da atual: troca a versão, as `url`, os `sha256` e o `recommended`, e mantém o resto do arquivo, inclusive os comentários. Antes de gravar, ele baixa **todos** os arquivos e compara com o hash que o fabricante publica. Se um não bater, nada muda.

- **Depois dele:** revise o `git diff` e siga [Validar e publicar](#validar-e-publicar), com o teste de instalação. Ele não confere se o conteúdo do pacote mudou, como o caminho em `bin`.
- **`postman`:** o fabricante só publica o SHA-1. O comando confere o download com ele e grava o `sha256` do arquivo conferido.
- **`docker-cli`, `docker-engine` e `containerd`:** troca a versão de cada Ubuntu. Atualize os três juntos.
- **`mysql`, `nvm`, `psql`, `pyenv` e os pacotes de Ubuntu do `podman`:** ele recusa, porque não acha um hash publicado para conferir. Faça à mão.
- **Para manter a versão antiga** ao lado da nova, faça à mão.

### À mão

Exemplo com o `jq`, de `1.8.2` para uma versão `X.Y.Z`:

1. Gere o hash do download de **cada** plataforma:

   ```sh
   make catalog-hash URL=https://github.com/jqlang/jq/releases/download/jq-X.Y.Z/jq-linux-amd64
   ```

2. Compare com o hash que o fabricante publica (veja [Onde conferir o hash](#onde-conferir-o-hash)). Se não bater, pare e investigue.
3. No `utilities/jq.yaml`, copie o bloco da versão atual dentro de `versions`, troque a versão, as `url` e os `sha256`, e aponte `recommended` para a nova:

   ```yaml
   recommended: X.Y.Z
   versions:
     X.Y.Z:
       # bloco novo
     1.8.2:
       # bloco antigo, continua instalável com --version
   ```

4. Procure a versão antiga no resto do bloco novo. Em alguns softwares ela aparece fora da `url`:

   | Software | O que também muda |
   |---|---|
   | `github-cli` | `bin` do macOS (`gh_<versão>_macOS_<arch>/bin/gh`) |
   | `nvm` | `init` (`nvm-<versão>/nvm.sh`) |
   | `pyenv` | `bin` (`pyenv-<versão>/bin/pyenv`) |
   | `jetbrains-toolbox` | `bin` (`jetbrains-toolbox-<versão>/bin/jetbrains-toolbox`; no arm64, `<versão>-arm64`) |
   | `mysql` | `bin` (`mysql-<versão>-macos15-<arch>/bin/mysql`); no Ubuntu, a versão é a do pacote, com o limite `os` de cada Ubuntu. A `url` de macOS em `Downloads/` vale para as versões recentes; as antigas ficam em `archives/mysql-8.4/` |
   | `psql` | no Ubuntu, a versão e o nome do pacote (`postgresql-client-<maior>`), com o limite `os` de cada Ubuntu |
   | `redis-cli` | as duas versões: a do pacote (Linux) e a do brew (macOS), que precisa ser a atual da fórmula. O `recommended` é a do pacote |
   | `podman` | no Ubuntu, a versão é a do pacote, com o limite `os` de cada Ubuntu; o `recommended` do software é a versão do macOS |
   | `podman-desktop` | `bin` (`podman-desktop-<versão>-x64/podman-desktop`; no arm64, `-arm64`) |
   | `vscode` | o commit na `url` e, no `.deb`, o número depois da versão |
   | `docker-cli` | as três versões: a do pacote de cada Ubuntu, com o limite `os`, e a do brew, que precisa ser a atual da fórmula. O `recommended` é a do Ubuntu mais novo |
   | `docker-desktop` | o número do build na `url`, em todas as plataformas |
   | `docker-engine` e `containerd` | as duas versões, uma por Ubuntu, com o limite `os`. Atualize junto com o `docker-cli` |
   | `poetry` | só a versão: `source: uv` não tem `url` nem `sha256` |

5. Siga [Validar e publicar](#validar-e-publicar).

Manter a versão antiga é opcional: ela serve para quem precisa de `install --version` ou está num sistema que a nova não atende. Se ela tem falha de segurança, não apague: [revogue](#revogar-ou-remover).

Quem já instalou recebe a versão nova com `mb software update`, depois de atualizar o plugin. Quem fixou uma versão continua nela (veja [Versão fixada](../README.md#versão-fixada-pin)).

## Adicionar um software

1. Confirme que o software foi homologado e escolha um download oficial, por `https` e com a versão no endereço. Link do tipo `latest` não serve: o arquivo muda e o `sha256` deixa de bater.
2. Copie o arquivo mais parecido:

   | O download é | Copie |
   |---|---|
   | Um executável solto | `utilities/jq.yaml` |
   | Um executável solto que o instalador oficial guarda por versão (campo `versions_dir`) | `ai/claude-code.yaml` |
   | `.tar.gz` com executáveis | `languages/uv.yaml` |
   | App: `.deb` no Linux e `.dmg` no macOS | `databases/dbeaver.yaml` |
   | App: `.zip` com `.app` no macOS | `editors/vscode.yaml` |
   | `.deb` instalado para todos, com `sudo` | `ai/claude-desktop.yaml` |
   | `.deb` dentro de um `.zip` | `ai/claude-desktop.yaml`, com o campo `inner` |
   | Script carregado pelo shell (campo `init`) | `languages/nvm.yaml` |
   | Ferramenta Python do PyPI | `languages/poetry.yaml` |

3. Salve como `<software>.yaml`, na [pasta](#pastas) do assunto. O nome do arquivo e o campo `name` são iguais: letras minúsculas, números e hífen, sem começar por hífen.
4. Escreva a `description` em inglês, curta, e o `homepage` com o site oficial: os dois aparecem no `mb software info`.
5. Ajuste os demais campos conforme o [Formato do catálogo](FORMAT.md) e preencha `bin` com o caminho do executável **dentro** do pacote. Para descobrir, liste o conteúdo:

   ```sh
   tar -tzf pacote.tar.gz
   dpkg-deb -c pacote.deb
   unzip -l pacote.zip
   ```

   No `.deb`, aponte para o arquivo real: link absoluto (`-> /usr/...` na listagem) é recusado. Em `.dmg` e em `.zip` com `.app`, use `app` com o nome do aplicativo, sem `.app`, no lugar de `bin`.
6. Para o `mb software list` reconhecer uma cópia instalada por fora e mostrar a versão dela, preencha o que couber:
   - `version_command`: o comando que mostra a versão sem abrir janela (`[code, --version]`). Dispensável com `verify.type: command`, que já serve para isso.
   - `flatpak`: o ID do app no Flatpak (`io.dbeaver.DBeaverCommunity`), se ele é distribuído por lá.
7. Preencha, se for o caso:
   - `verify`: confere a versão do que foi baixado. Fica na versão ou, se os formatos mudam entre os sistemas, em cada artefato: `dpkg` no `.deb`, `plist` no `.dmg` e no `.zip` com `app`, `command` no executável que mostra a versão sem abrir janela (exemplo: `databases/dbeaver.yaml`).
   - `companions`: outros softwares do catálogo de que ele depende (exemplo: `containers/podman-desktop.yaml`). Veja [Declarar complementos](FORMAT.md#declarar-complementos).
   - `setup`: comandos de configuração antes ou depois de instalar, atualizar e remover (exemplos: `containers/podman.yaml` e, com script, `api/postman.yaml`). Por padrão, o plugin pergunta antes de rodar; `ask: false` dispensa a pergunta. Veja [Declarar configuração](FORMAT.md#declarar-configuração).
   - Os dois podem ficar também numa versão ou num artefato, quando mudam entre eles. Veja [Por versão ou por plataforma](FORMAT.md#por-versão-ou-por-plataforma).
   - `hidden: true`: é só uma peça de outro e não faz sentido sozinho.
   - `update_only: true`: já vem instalado nas máquinas, e o plugin só deve atualizar. Exige `.deb` de escopo `system`. Veja [Atualizar uma cópia de fora](../README.md#atualizar-uma-cópia-de-fora).
8. Gere e confira o `sha256` de cada plataforma, como em [Atualizar a versão](#atualizar-a-versão).
9. Se houver alguma restrição que afete quem usa, acrescente-a a [Limites conhecidos](../README.md#limites-conhecidos), no README do plugin.
10. Siga [Validar e publicar](#validar-e-publicar).

Declare só as plataformas que têm download: `linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`. Para um software só de Linux ou só de macOS, veja a seção abaixo.

### Só para Linux ou só para macOS

Não há um campo para isso: vale o que está em `artifacts`. Para um software só de macOS, declare apenas as chaves `darwin/*`; só de Linux, apenas as `linux/*` (como no `ai/claude-desktop.yaml`).

No outro sistema, o software não aparece no `mb software list`, a menos que já esteja instalado. O `mb software list --all` mostra todos, com o status `unavailable`.

Se só uma versão antiga tem download para o sistema, é ela que a pessoa recebe. Com `source: apt`, `brew` ou `uv`, que não têm `artifacts`, o software aparece em todos os sistemas, a menos que o campo `os` limite.

### Só para algumas versões do Ubuntu ou do macOS

Use o campo `os` na versão do software:

```yaml
recommended: 2.0.0
versions:
  2.0.0:
    source: github
    os:
      ubuntu: ">=24.04"
```

Mantenha no arquivo uma versão antiga sem esse limite se quiser atender quem está num sistema anterior: essa pessoa recebe a mais nova compatível. Sem ela, o software não aparece para quem está fora do limite.

Os formatos aceitos e as regras completas estão em [Versão do sistema](FORMAT.md#versão-do-sistema).

## Onde conferir o hash

O `make catalog-hash` diz o hash do que **você** baixou. A conferência só vale contra um valor publicado pelo fabricante.

| Software | Onde está o hash oficial |
|---|---|
| `bruno`, `dbeaver`, `flameshot`, `github-cli`, `goenv`, `jq`, `mockoon`, `podman` (macOS), `podman-desktop`, `snyk`, `uv` | `digest` do arquivo no release do GitHub (comando abaixo) |
| `claude-code` | `<versão>/manifest.json`, na mesma pasta base da `url` |
| `claude-desktop` | [`Packages` do repositório apt](https://downloads.claude.ai/claude-desktop/apt/stable/dists/stable/main/binary-amd64/Packages); para arm64, troque `binary-amd64` por `binary-arm64` |
| `docker-cli` (Ubuntu), `docker-engine` e `containerd` | [`Packages` do repositório apt da Docker](https://download.docker.com/linux/ubuntu/dists/noble/stable/binary-amd64/Packages), pacotes `docker-ce-cli`, `docker-ce` e `containerd.io`; troque `noble` por `resolute` no 26.04 e `binary-amd64` por `binary-arm64` para arm64 |
| `docker-desktop` | `checksums.txt`, na mesma pasta de cada `url` |
| `google-chrome` | [`Packages` do repositório apt](https://dl.google.com/linux/chrome/deb/dists/stable/main/binary-amd64/Packages), pacote `google-chrome-stable`; para arm64, troque `binary-amd64` por `binary-arm64` |
| `1password` | [`Packages` do repositório apt](https://downloads.1password.com/linux/debian/amd64/dists/stable/main/binary-amd64/Packages), pacote `1password` |
| `jetbrains-toolbox` | a própria `url` com `.sha256` no fim; a versão atual está em `https://data.services.jetbrains.com/products/releases?code=TBA&latest=true&type=release`, campo `build` |
| `podman` (Ubuntu) | campo `SHA256` do pacote `podman` no `Packages.xz` do Ubuntu, em `http://archive.ubuntu.com/ubuntu/dists/<série>/universe/binary-amd64/` (`<série>-updates` para as atualizações); para arm64, `http://ports.ubuntu.com/ubuntu-ports/dists/<série>/universe/binary-arm64/` |
| `psql` e `mysql` (Ubuntu) | como no `podman`, trocando `universe` por `main`; os pacotes são `postgresql-client-<maior>` e `mysql-client-core` (`mysql-client-core-8.0` no 24.04) |
| `postman` | só SHA-1: `https://dl.pstmn.io/changelog?channel=stable&platform=<plataforma>`, campo `hash` da versão. A plataforma é o fim da `url` (`linux64`, `osx_arm64`). Confira o download com `sha1sum` e grave o `sha256` do mesmo arquivo |
| `redis-cli` (Ubuntu) | [`Packages` do repositório apt da Redis](https://packages.redis.io/deb/dists/noble/main/binary-amd64/Packages), pacote `redis-tools`; para arm64, troque `binary-amd64` por `binary-arm64` |
| `vscode` | `https://update.code.visualstudio.com/api/versions/<versão>/<plataforma>/stable`, campo `sha256hash`; a resposta também traz a `url` a usar. Plataformas: `linux-deb-x64`, `linux-deb-arm64`, `darwin`, `darwin-arm64` |

```sh
gh release view jq-1.8.2 --repo jqlang/jq --json assets \
  --jq '.assets[] | "\(.digest)  \(.name)"'
```

O `nvm` e o `pyenv` usam o arquivo de código-fonte que o GitHub gera a partir da tag (`archive/refs/tags/...`), que não aparece entre os arquivos do release e não tem `digest`. O `psql` e o `mysql` do macOS também não têm `sha256` publicado que o catálogo use. Para eles, e para qualquer software sem hash oficial, registre isso na descrição do PR.

## Revogar ou remover

**Recomendar outra versão numa plataforma só** (a nova tem problema no macOS, por exemplo): marque `recommended: true` no artefato dessa plataforma, na versão que ela deve usar. As outras plataformas seguem o `recommended` do software. Essa marca não avança sozinha: ao publicar uma versão nova, mova-a ou apague-a, senão a plataforma fica na antiga.

```yaml
recommended: 2.0.0
versions:
  2.0.0:
    # ...
  1.9.0:
    source: url
    artifacts:
      darwin/arm64:
        # ...
        recommended: true        # macOS arm64 fica na 1.9.0
```

**Revogar uma versão** (falha de segurança, release com problema): marque `revoked: true` e aponte `recommended` para outra (apague também o `recommended: true` dos artefatos dela). Ela deixa de instalar, e o próximo `mb software update` troca a versão de quem a tem, mesmo fixada.

```yaml
versions:
  1.8.1:
    source: github
    revoked: true
```

O resto do bloco continua no arquivo. Apagar a versão em vez de revogar deixa nela quem a fixou.

**Remover um software**: apague o `<software>.yaml` e o que o README do plugin diz dele. Isso não desinstala nada: quem já tem continua com ele, sem atualizações, e pode usar `mb software remove <software>`.

## Validar e publicar

1. Suba o `version` do [`manifest.yaml`](../manifest.yaml) se o plugin já tem tag publicada com a versão atual. Mudança só no catálogo também conta.
2. Valide o catálogo e o repositório:

   ```sh
   make -C company/plugins/software catalog-check
   make validate
   ```

3. Teste a instalação de verdade, numa pasta pessoal temporária, para não mexer na sua:

   ```sh
   make build
   (
     export HOME="$(mktemp -d)"
     unset XDG_CONFIG_HOME XDG_DATA_HOME XDG_STATE_HOME XDG_CACHE_HOME
     mb plugins marketplace link company
     mb software install jq
     mb software list --installed
     mb software remove jq --yes
   )
   ```

   Software ou artefato com `scope: system` instala na máquina toda, mesmo com `HOME` temporário: teste numa máquina virtual.
4. Abra o PR. Depois do merge na `main`, o CI cria a tag e a versão nova fica disponível. Nunca crie a tag à mão.

O teste só cobre a sua plataforma. Diga no PR em quais você instalou.

## Erros comuns no `catalog-check`

| Mensagem | O que fazer |
|---|---|
| `name "x" must equal the file name "y"` | Iguale o campo `name` ao nome do arquivo |
| `field x not found in type ...` | Campo com nome errado ou no nível errado |
| `recommended version "x" does not exist` | Inclua a versão em `versions` ou corrija `recommended` |
| `recommended version "x" is revoked` | Aponte `recommended` para uma versão não revogada |
| `sha256 is required` | Falta o hash da plataforma indicada; `verify` não o substitui |
| `format binary needs exactly one bin` | Em `format: binary`, liste um só nome em `bin` |
