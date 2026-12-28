# Formato do catálogo

Referência dos campos do YAML. O passo a passo de manutenção está no [README do catálogo](README.md).

Um arquivo `catalog/<pasta>/<software>.yaml` por software. A pasta só organiza os arquivos (veja [Pastas](README.md#pastas)): o nome do software é único no catálogo todo. Campo desconhecido é erro.

```yaml
name: jq                         # igual ao nome do arquivo; minúsculas, números e hífen
description: Command-line JSON processor
homepage: https://jqlang.org     # opcional: site oficial, em https
kind: cli                        # cli ou app
scope: user                      # user (padrão) ou system; um artefato pode trocar o seu
recommended: 1.8.2               # versão que install e update usam; existe e não é revoked; um artefato pode trocar a da sua plataforma
versions:
  1.8.2:
    source: github               # github, url, apt, brew ou uv
    revoked: false
    verify:                      # opcional: conferência a mais, depois do sha256
      type: command              # command, dpkg, brew ou plist
      bin: jq                    # command: executável (nome ou caminho de um bin)
      args: [--version]          # command: padrão --version
    artifacts:                   # github e url: um por plataforma (GOOS/GOARCH)
      linux/amd64:
        url: https://github.com/jqlang/jq/releases/download/jq-1.8.2/jq-linux-amd64
        sha256: b1c22172dd303f3be49e935aa56aa48a8b7a46e0bc838b4997d3bb451495870f
        format: binary           # binary, tar.gz, zip, deb, dmg ou pkg
        bin: [jq]                # executáveis a linkar em ~/.local/bin
      darwin/arm64:
        url: https://github.com/jqlang/jq/releases/download/jq-1.8.2/jq-macos-arm64
        sha256: 2d75340ba57a4b4b4c8708a21c2dc8e958a48aaa8bba13b27f77f6e4c0eca07e
        format: binary
        bin: [jq]
```

| Campo | Regra |
|---|---|
| `source: github` ou `url` | Exige `artifacts`. Cada artefato tem `url` (`https`), `format` e `sha256`; o `verify` da versão não substitui o `sha256`. |
| `sha256` | 64 caracteres hexadecimais minúsculos, como o `sha256sum` imprime. |
| Chave do artefato | `linux/amd64`, `linux/arm64`, `darwin/amd64` ou `darwin/arm64`. |
| `os` | Opcional, na versão: limita às versões do sistema indicadas (`ubuntu: ">=24.04"`, `macos: ">=14"`). Veja [Versão do sistema](#versão-do-sistema). |
| `source: apt` | Exige `package`. Para `kind: cli`, exige `bin` na versão. Não leva `artifacts`. |
| `source: brew` | Exige `formula`. Não linka nada: o brew é dono dos arquivos. |
| `source: uv` | Exige `package` (nome do projeto no PyPI) e `bin` na versão, cada um só o nome do comando. Não leva `sha256` nem `artifacts`; só `kind: cli` e escopo `user`. O plugin roda `uv venv --managed-python --relocatable` e `uv pip install <package>==<versão>` (os dois com `--no-config`) numa pasta da versão. Usa o `uv` do `PATH` ou, se não houver, o que o plugin instalou. Declare `companions: [uv]`, para o `install` oferecê-lo. |
| `init` | Para ferramenta que é função de shell, sem binário (o `nvm`): o caminho, dentro do pacote, do script que o shell carrega (`nvm-0.42.0/nvm.sh`). Se um artefato tem, todos os artefatos de todas as versões do software também precisam ter. Exige `kind: cli`, `source: github` ou `url`, escopo `user` e `format: tar.gz` ou `zip`. |
| `env` | Só com `init`, na versão: variáveis definidas antes do `init`, se a pessoa ainda não as definiu. Valor é um caminho simples, que pode começar com `~/` (`NVM_DIR: ~/.nvm`). |
| `env_links` | Só com `init`, no artefato: arquivos do pacote que a ferramenta procura na pasta de uma variável de `env` (`NVM_DIR: [nvm-0.42.0/nvm-exec, nvm-0.42.0/nvm.sh]`). Os links são criados quando o shell carrega; arquivo ou link da própria pessoa não é tocado. |
| `bin` | Caminhos relativos dentro do pacote (sem `/` no início, sem `..`, sem `\`); cada um vira um link com o nome-base, que não pode se repetir. Em `format: binary` é exatamente um e o arquivo é salvo com esse nome. Em `apt`, fica na versão; nas demais fontes, no artefato. Não vale para `dmg` nem para `zip` com `app`. |
| `app` | O nome do `.app` sem a extensão. Obrigatório para `kind: app` com `format: dmg`. Num `format: zip` (só `darwin/*`), faz o plugin mover `<app>.app`, da raiz do zip, para `~/Applications`; aí o artefato não leva `bin`. Não vale para os outros formatos. |
| `inner` | Só com `format: deb`: o caminho do `.deb` dentro do `.zip` que a `url` baixa (`flameshot-15.0.0-1.ubuntu-24.04.amd64.deb`), para release que só o publica zipado. O `sha256` é o do `.zip`, conferido antes de abrir. |
| `scope` | `user` (padrão) ou `system`, no software. Num artefato, vale só para aquela plataforma e vence o do software. `system` só aceita `format: deb` ou `pkg`. |
| `homepage` | Opcional: o site oficial, em `https`. Aparece no `info` e vira o link do nome no `list`. |
| `version_command` | Opcional: o comando e os argumentos que mostram a versão de uma cópia instalada por fora (`[code, --version]`). Só para software sem `verify.type: command`, que já serve para isso. O comando tem de responder sem abrir janela. Com `init`, o plugin carrega o script num `bash` separado e chama a função ali (`[nvm, --version]`). |
| `flatpak` | Opcional: o ID do app no Flatpak (`io.dbeaver.DBeaverCommunity`). Serve só para reconhecer uma cópia instalada por ele; o plugin não instala por Flatpak. |
| `versions_dir` | Opcional: a pasta em que o instalador oficial guarda cada versão como um arquivo com o nome dela (`~/.local/share/claude/versions`). O plugin instala ali, no lugar de `~/.local/opt`, e assume a cópia que o instalador oficial deixou. Fica dois ou mais níveis abaixo de `~/.local/share/`. Exige `format: binary`, escopo `user` e versões em números (`1.2.3`). Veja [Pasta compartilhada](../README.md#pasta-compartilhada-com-o-instalador-oficial). |
| `companions` | Opcional: nomes de outros softwares do catálogo de que este depende para funcionar (`[podman]`). Pode ficar no software, na versão ou no artefato. Veja [Declarar complementos](#declarar-complementos). |
| `setup` | Opcional: comandos de configuração, antes ou depois de instalar, atualizar e remover. Pode ficar no software, na versão ou no artefato. Veja [Declarar configuração](#declarar-configuração). |
| `upstream` | Opcional, só para quem mantém o catálogo: onde o fabricante publica as versões do `.deb`. Leva `apt` (endereço `https` do índice `Packages`, sem compressão, do Ubuntu da versão `recommended`) e `package` (nome do pacote). Quem lê é o `make catalog-outdated`; o plugin ignora. |
| `hidden` | Opcional: `true` tira o software do `list`, das listas de escolha e do <kbd>Tab</kbd> enquanto ele não está instalado. Os comandos continuam aceitando o nome, então não serve para impedir a instalação: para isso, use `revoked`. |
| `update_only` | Opcional: `true` para um software que já vem nas máquinas. O `update <software>` atualiza a cópia que existe, e o `install` recusa. Ele fica fora do `list` de quem não o tem. Todos os artefatos têm de ser `.deb` de escopo `system`, e ele não pode ser complemento de outro. |
| `recommended` | No software, a versão recomendada (obrigatório). Num artefato, `recommended: true` torna aquela versão a recomendada só naquela plataforma, no lugar da do software, mesmo sendo mais nova que ela. No máximo uma versão por plataforma, e não pode ser `revoked`. |
| `format: pkg` | Só com `scope: system`. |
| `verify` | Opcional: confere se o arquivo baixado é mesmo a versão do catálogo; se não for, a instalação é cancelada. Pode ficar na versão ou no artefato, e o do artefato vence. Use no artefato quando os formatos mudam entre os sistemas (`dpkg` no `.deb`, `plist` no `.dmg`). Não confunda com `version_command`, que lê a versão de uma cópia instalada por fora e nunca cancela nada. |
| `verify.type: command` | Roda o executável de `bin` com `args` (padrão `--version`) e compara a versão. O comando tem de responder sem abrir janela. Só escopo `user`. |
| `verify.type: dpkg` | Compara o campo `Version` do `.deb` com a versão do catálogo (só `deb`). A revisão do pacote pode sobrar (`4.99.0-245822` vale para `4.99.0`) e a época do Debian é ignorada (`6:8.12.2` vale para `8.12.2`). |
| `verify.type: plist` | Lê `CFBundleShortVersionString` do `.app` (`dmg`, ou `zip` com `app`). |
| `verify.type: brew` | Confere `brew list --versions` (só `brew`, é o padrão dele). |

## Versão do sistema

O campo `os` diz em que versões do Ubuntu e do macOS aquela versão do software instala:

```yaml
recommended: 2.0.0
versions:
  2.0.0:
    source: github
    os:
      ubuntu: ">=24.04"
      macos: ">=14"
    # ...
  1.9.0:                         # para quem está no Ubuntu 22.04
    source: github
    # ...
```

| Limite | Aceita |
|---|---|
| `">=24.04"` | 24.04 ou mais novo |
| `"<26"` | antes do 26 |
| `">=22.04, <25"` | as duas condições juntas |
| `"24"` | só a série 24 (24.04, 24.10) |
| `"24.04"` | só o 24.04 |

- As chaves são `ubuntu` e `macos`. Um limite só de `macos` não restringe o Linux, e vice-versa. Com limite de `ubuntu`, outras distribuições (Debian, Mint) ficam de fora.
- `install` e `update` usam a `recommended` do artefato da plataforma, se houver, ou a do software. Se ela não serve para a máquina, por causa do `os` ou por falta de download, usam a versão **mais nova compatível abaixo dela**. Versão mais nova que a `recommended` nunca é escolhida sozinha.
- Depois que a pessoa atualiza o sistema, o próximo `update` passa para a versão que ficou compatível.
- `install --version` de uma versão incompatível é recusado antes do download, com o motivo.
- Sem nenhuma versão compatível, o software some do `list` (`--all` mostra) e o `update` pula quem já o tem instalado.
- Se o plugin não consegue ler a versão do sistema, versões com limite para ele não instalam.

## Declarar complementos

```yaml
name: podman-desktop
companions: [podman]
```

- Use quando o software não funciona, ou perde a função principal, sem o outro. Para uma simples sugestão, prefira a documentação.
- Cada nome precisa existir no catálogo, sem repetição. Um complemento não pode ter complementos.
- A versão instalada do complemento é a recomendada dele. Não dá para pedir outra.
- Um complemento sem versão para a máquina é ignorado: não há pergunta, e o principal é instalado.
- Se o complemento não faz sentido sozinho, marque-o com `hidden: true`.

## Declarar configuração

```yaml
name: podman
setup:
  after_install:
    - run: [/opt/podman/bin/podman, machine, init, --now]
      description: Create and start the virtual machine that runs the containers
      os: macos
```

| Momento | Quando roda | Comandos do catálogo que já existem |
|---|---|---|
| `before_install` | Antes da primeira instalação, com os complementos já instalados. | Só os dos complementos. |
| `after_install` | Depois da primeira instalação. | Os do software e os dos complementos. |
| `before_update` | Antes de trocar de versão. | Os do software (versão antiga) e os dos complementos. |
| `after_update` | Depois de trocar de versão. | Os do software (versão nova) e os dos complementos. |
| `before_remove` | Antes de remover. | Os do software e os dos complementos. |
| `after_remove` | Depois de remover, com os complementos ainda instalados. | Só os dos complementos. |

Ao lado dos momentos, `ask` diz se o plugin pergunta antes de rodar:

```yaml
setup:
  ask: false            # padrão: true, sempre pergunta
  after_install:
    - run: [tool, init]
      description: Create the default settings
```

Use `ask: false` só para o que faz parte da instalação e a pessoa não teria por que recusar, como um atalho no menu. Para baixar algo grande, criar máquina virtual ou apagar dados, deixe a pergunta.

Cada passo tem:

| Campo | Regra |
|---|---|
| `run` | Obrigatório: o comando e os argumentos, em lista. Não passa por um shell: `\|`, `&&`, `$VAR` e `~` só funcionam com `[sh, -c, ...]`. |
| `description` | Obrigatório: o que o comando faz, em inglês e numa linha. Aparece na pergunta. |
| `os` | Opcional: `linux` ou `macos`. Sem ele, vale para os dois. |

- **Qualquer programa da máquina:** um comando do software, de um complemento ou do sistema (`sh`, `git`, `open`). O plugin não confere antes se o do sistema existe: se faltar, o passo falha.
- **Comando de outro software do catálogo** só se ele for complemento, e o do próprio software só enquanto está instalado (tabela acima). O `make catalog-check` recusa os demais casos.
- **Nome ou caminho completo.** Caminho completo pede `os`, e caminho relativo é recusado. Use o caminho quando o instalador põe o comando numa pasta que o terminal atual ainda não tem no `PATH`, como o `.pkg` do `podman`.
- **Script:** use `[sh, -c, ...]` com o texto em bloco `>-`, que vira uma linha só, e comece com `set -e`. Para achar a pasta do app, siga o link: `readlink -f "$HOME/.local/bin/<comando>"`. Ela muda a cada versão: não a grave em nenhum arquivo.
- **O que o `setup` cria, o `setup` apaga.** O `remove` não conhece esses arquivos: declare o `after_remove`. Exemplo completo, de atalho no menu: `api/postman.yaml`.
- Os passos de um momento rodam em ordem e param na primeira falha.
- Software com `init` é uma função de shell: o `setup` não consegue rodá-lo.
- `before_remove` que apaga dados da pessoa precisa dizer isso na `description`.
- Evite `sudo` e editar o `~/.zshrc`: prefira escrever a instrução em [Limites conhecidos](../README.md#limites-conhecidos).

## Por versão ou por plataforma

`companions` e `setup` podem ficar no software, na versão ou no artefato. Vale o mais específico: artefato, depois versão, depois software.

```yaml
companions: [podman]             # vale para tudo, menos onde houver outro
versions:
  2.0.0:
    source: github
    companions: [podman, jq]     # só na 2.0.0
    artifacts:
      linux/amd64:
        # ...                    # usa o da versão: podman e jq
      darwin/arm64:
        # ...
        companions: []           # nenhum
```

- **Substitui, não soma.** O campo mais específico troca o outro inteiro. Um `setup` no artefato só com `after_install` não herda o `before_remove` do software: repita o que ainda vale.
- **Vazio desliga:** `companions: []` ou `setup: {}`.
- Os dois campos são independentes: trocar um não muda o outro.
- O `install` e o `update` usam o que a versão nova declara; o `remove`, o que a versão instalada declara. Se ela saiu do catálogo, vale o do software.
- Se a versão nova deixa de ter um complemento, ele continua instalado, e o `remove` do principal não o oferece mais. Para tirá-lo, remova-o pelo nome.
- `apt`, `brew` e `uv` não têm artefatos: use o software ou a versão.
- Para mudar só o comando entre Linux e macOS, o campo `os` do passo é mais curto que um `setup` por artefato.

## App Linux em `.deb`

Exemplo de app Linux como `.deb` em espaço de usuário, com atalho no menu:

```yaml
name: bruno
description: Open-source API client
homepage: https://www.usebruno.com
kind: app
recommended: 4.4.0
versions:
  4.4.0:
    source: github
    verify:
      type: dpkg
    artifacts:
      linux/amd64:
        url: https://github.com/usebruno/bruno/releases/download/v4.4.0/bruno_4.4.0_amd64_linux.deb
        sha256: 5d9e05b4fd2c4ecfbf24fc4280622d4c3a17db22c5ab709eea8ab13db46cf2a0
        format: deb
        bin: [opt/Bruno/bruno]
```

Do `.deb` de usuário, o plugin copia `usr/share/applications/*.desktop` para `~/.local/share/applications`, apontando `Exec=` (também depois de `env VAR=valor`), `Path=` e `Icon=` que começam com `/usr/` ou `/opt/` para a pasta da versão. `TryExec=` não é reescrito.

## Limites do formato

- **`bin` de `deb` e `apt`:** aponte para o arquivo real. Um link absoluto do pacote (por exemplo `usr/bin/code`, que aponta para `/usr/share/code/code`) é recusado.
- **`apt`:** só oferece as versões que o repositório da máquina tem. Versão com época do Debian (`1:2.3`) não é suportada.
- **`brew`:** não instala versão arbitrária. A versão do catálogo precisa ser a atual da fórmula; o plugin roda o brew sem auto-update.
- **`uv`:** as dependências do pacote são resolvidas na hora da instalação, e o catálogo não as fixa.
- **Escopo `system`:** só `.deb` e `.pkg`, sempre com `sha256`.
- **Download sem versão no endereço** não dá para fixar com `sha256`. É por isso que o `claude-desktop` não tem macOS.

## Como uma cópia de fora é reconhecida

O `list` mostra `installed outside mb` quando acha, nesta ordem:

1. No `PATH`, o comando com o nome exato do `bin` (o `postman`, do Postman CLI, não conta como o app `Postman`); o `.app` em `/Applications` e `~/Applications`; a pasta da ferramenta com `init` (`~/.nvm`); e, no escopo `system` do Linux, o pacote do `dpkg` com o nome que está no arquivo da `url` (`<pacote>_<versão>_<arch>.deb`) ou, sem ele, com o nome do software.
2. O ID `flatpak` do catálogo, no `flatpak list`.

A versão vem do `dpkg`, do `flatpak`, do `snap`, do `Info.plist` do `.app` ou, só nos softwares com `verify.type: command` ou `version_command`, de rodar o comando que eles indicam, por até 2 segundos. Nos demais, fica `-`.
