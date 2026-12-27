# software

Instala e atualiza os softwares aprovados pela empresa, no Ubuntu e no macOS. É o texto que `mb plugins docs software` mostra.

Só entra no catálogo o que alguém homologou: o plugin baixa de endereço `https` fixado no catálogo, confere o `sha256` e instala na pasta da própria pessoa, sem `sudo`. Só um software, ou um artefato dele, declarado com `scope: system` pede administrador.

> O catálogo inicial (`1password`, `bruno`, `claude-code`, `claude-desktop`, `containerd`, `dbeaver`, `docker-cli`, `docker-desktop`, `docker-engine`, `flameshot`, `github-cli`, `goenv`, `google-chrome`, `jetbrains-toolbox`, `jq`, `mockoon`, `mysql`, `nvm`, `podman`, `podman-desktop`, `poetry`, `postman`, `psql`, `pyenv`, `redis-cli`, `snyk`, `uv`, `vscode`) é uma proposta, pendente de aprovação de quem homologa. Troque ou apague os itens antes de divulgar o plugin.

## Uso

    mb software list [--all] [--kind <tipo>] [--installed | --missing | --outdated] [--filter | --json]
    mb software info [software] [--json]
    mb software install [software] [--version <versão>] [--with-companions] [--with-setup | --without-setup] [--yes]
    mb software update [software] [--force] [--with-setup | --without-setup]
    mb software remove [software] [--with-companions] [--with-setup | --without-setup] [--yes]

`mb soft` é o mesmo que `mb software`: `mb soft install jq`. Exige um `mb` que aceite alias de plugin; um mais antigo recusa o plugin com `unknown field "aliases"`.

| Comando | O que faz |
|---|---|
| `list` (ou `ls`) | Mostra os softwares do catálogo que têm versão para esta máquina, e os já instalados: a versão recomendada para ela, a instalada e o estado (veja [Lista de softwares](#lista-de-softwares)). Só mostra: não registra nem altera nada. |
| `info` | Mostra a descrição, o estado (o mesmo do `list`), a versão instalada, o site e as versões, com as notas `recommended`, `installed`, `revoked` ou o motivo de não servir para esta máquina. No fim, sugere o comando de instalar ou atualizar, quando couber. Também só mostra. `--json` imprime tudo para scripts (veja [Info em JSON](#info-em-json)). |
| `install` (ou `i`) | Instala a versão recomendada. `--version` instala outra versão do catálogo e a **fixa**: `update` deixa de mexer nela (veja [Versão fixada (pin)](#versão-fixada-pin)). Se já existe uma cópia instalada por fora, pergunta antes (veja [Cópia instalada por fora](#cópia-instalada-por-fora)). |
| `update` (ou `up`) | Atualiza um software, ou todos os que o plugin instalou, para a versão recomendada. Um pacote `.deb` do sistema instalado por fora também pode ser atualizado, pelo nome ou respondendo à pergunta do `update` sem nome (veja [Atualizar uma cópia de fora](#atualizar-uma-cópia-de-fora)). Sem `--force`, quem já está na versão fica como está. Versão revogada é trocada mesmo se estava fixada. |
| `update --force` | Baixa e reinstala mesmo na versão atual, e também atualiza software fixado, que deixa de ser fixado. |
| `remove` (ou `rm`, `uninstall`) | Desinstala o que o plugin instalou ou assumiu. O `mb` pede confirmação (`--yes` pula). Numa cópia instalada por fora, dá erro e diz como removê-la. |

O `info`, o `install` e o `remove` sem nome abrem uma lista com busca para escolher: o `info` mostra os softwares do `list`, o `install` só os que ainda não estão instalados e o `remove` só os instalados. No `install` e no `remove` dá para marcar vários (veja [Escolher vários](#escolher-vários)). <kbd>Esc</kbd> cancela e sai com `130`. Sem terminal ou com `--no-interactive`, a falta do nome é erro. O `update` sem nome atualiza todos os do plugin (veja [O que o `update` mostra](#o-que-o-update-mostra)).

## Exemplos

    mb software list
    mb software list --outdated
    mb software list --missing --json
    mb software list --outdated --filter
    mb software list --kind app --missing
    mb software install jq
    mb software install jq --version 1.8.2
    mb software update
    mb software update --force jq
    mb software remove jq --yes

## Escolher vários

Na lista do `install` e do `remove`, <kbd>Espaço</kbd> marca um software, <kbd>Ctrl</kbd>+<kbd>A</kbd> marca todos, <kbd>/</kbd> abre a busca e <kbd>Enter</kbd> confirma. É preciso marcar pelo menos um. Na linha de comando continua um nome por vez.

Com mais de um marcado, a saída é como a do `update`, com uma linha por software e o total:

```text
✔ jq  installed 1.8.2
✔ uv  installed 0.13.0

2 installed
```

- **Perguntas:** todas vêm antes da primeira mudança. Cancelar uma delas não instala nem remove nada. Dizer não à pergunta da [cópia por fora](#cópia-instalada-por-fora) deixa só aquele software de fora.
- **Falha:** os outros seguem, e o comando sai com `1` no fim. Quem depende de um complemento que falhou não é instalado.
- **Complementos:** um complemento comum a vários é perguntado e instalado uma vez só. No `remove`, ele fica se outro software que não foi marcado ainda o usa, ou se a remoção de um dos marcados que o usam falhou.
- **`--version`:** só vale para um software. Com mais de um marcado, é erro.
- **Confirmação do `remove`:** a do `mb` vem antes da lista, então o plugin confirma de novo com os nomes (`Remove jq, uv?`), mesmo com um só marcado. `--yes` pula as duas.

## O que o `update` mostra

Sem nome, cada software que mudou, falhou ou foi pulado ganha uma linha assim que termina. Os que já estavam em dia entram só no total:

```text
✔ jq              1.8.1 -> 1.8.2
✔ docker-desktop  4.98.0 -> 4.99.0
✖ goenv 3.2.3: sha256 mismatch: want 7a35..., got 0000...
- uv              skipped, pinned to 0.13.0

2 updated, 1 failed, 1 skipped, 14 already up to date
```

- **Falha:** os outros softwares seguem, e o comando sai com `1` no fim.
- **Etapa atual:** no terminal, uma linha mostra o que está em andamento e some quando ele termina: `goenv  downloading  ██████████░░░░░░░░░░   50%  3.5 of 6.9 MB  (1 of 2)`. Nos downloads em paralelo, há uma linha para cada um e o total embaixo (`2 of 6 downloaded`). Vale também para o `install`, o `update <software>` e o `remove` de um `.deb` ou de uma fórmula do `brew`. Sem o tamanho informado pelo servidor, mostra só o que já baixou. Nas origens `apt`, `brew` e `uv`, quem baixa é a ferramenta: aparece a etapa, sem percentual.
- **`--verbose`:** troca essa linha por uma mensagem por etapa, com a URL do download, e lista também os que já estavam em dia.
- **Fora do terminal:** uma mensagem por etapa e os resultados em texto (`updated jq 1.8.1 -> 1.8.2`, `skipped uv (pinned to 0.13.0)`), sem cor.
- **Downloads em paralelo:** o `update` sem nome e o `install` de mais de um software, complementos inclusive, baixam até 4 arquivos ao mesmo tempo. Só depois instalam, um por vez e na mesma ordem. Se um download falha, só ele e quem depende dele falham. As origens `apt`, `brew` e `uv` baixam na vez de cada uma.
- **<kbd>Ctrl</kbd>+<kbd>C</kbd>:** para o comando com `130` e apaga o download incompleto. O que já foi atualizado fica.

## Lista de softwares

O `mb software list` aceita estas flags:

| Flag | O que faz |
|---|---|
| `--all` | Inclui os softwares sem versão para esta máquina (`unavailable`), os ocultos (`hidden`) e os que o plugin só atualiza e não estão na máquina (`update only`). |
| `--kind` | Mostra só um tipo: `cli` ou `app`. Sem o valor (`--kind`), o `mb` pergunta qual, em terminal. Um `mb` mais antigo, sem essa pergunta, responde com erro de uso (`2`). |
| `--installed` | Mostra só o que está na máquina, instalado pelo plugin ou por fora. |
| `--missing` | Mostra só o que falta. |
| `--outdated` | Mostra só os instalados mais antigos que a recomendada, ou numa versão revogada, pelo plugin ou por fora. Versão fixada só entra se foi revogada. |
| `--filter` | Abre a lista com busca, também por versão e estado, e mostra o `info` do escolhido. Precisa de terminal. |
| `--json` | Imprime a lista para scripts (veja [Lista em JSON](#lista-em-json)). |

`--installed`, `--missing` e `--outdated` não se combinam entre si, nem `--filter` com `--json`. As demais combinações valem.

A coluna `STATUS` mostra o estado:

| Estado | O que quer dizer |
|---|---|
| `ok` | Instalado pelo plugin e em dia. |
| `ok, pinned` | Instalado pelo plugin e [fixado](#versão-fixada-pin): o `update` não mexe nele. |
| `not installed` | Não está na máquina. |
| `update available` | A recomendada é mais nova que a instalada, e o `mb software update` vai para ela. |
| `downgrade available` | O catálogo voltou a recomendada para uma versão mais antiga que a instalada, e o `update` vai para ela. |
| `needs sudo` | Não está instalado, e instalar pede administrador. Também aparece depois dos dois estados acima (`update available, needs sudo`). O `list` não confere se a sua conta tem. |
| `installed outside mb` | O plugin achou uma cópia instalada de outro jeito (`apt`, `brew`, à mão). A coluna `INSTALLED` traz a versão dela, ou `-` se não der para saber, e o `info` mostra onde ela está (veja [Limites conhecidos](#limites-conhecidos)). |
| `outdated, installed outside mb` | Essa cópia é mais antiga que a recomendada. O `update <software>` atualiza um [pacote `.deb` do sistema](#atualizar-uma-cópia-de-fora) ou um [comando solto](#comando-solto-em-localbin). Os demais, atualize pela ferramenta que a instalou. O `info` sugere o `update` quando ele serve. |
| `newer, installed outside mb` | Essa cópia é mais nova que a recomendada. |
| `installed outside mb, revoked` | A versão dessa cópia foi revogada. Também aparece com `outdated` ou `newer` na frente. O `update <software>` a troca pela recomendada nos mesmos casos da cópia desatualizada, e o `info` o sugere. As demais, troque pela ferramenta que a instalou. |
| `ok, missing <software>` | O software está instalado pelo plugin, mas falta um complemento dele (veja [Complementos](#complementos)). Também aparece depois de outros estados. |
| `not installed, hidden` | O software é oculto e só aparece com `--all` enquanto não está instalado. |
| `not installed, update only` | O plugin só atualiza este software, e a máquina não o tem. Só aparece com `--all`. |
| `version not in catalog, pinned` | A versão instalada está fixada e saiu do catálogo. `mb software update --force <software>` leva para a recomendada. |
| `not in catalog` | O plugin instalou, mas o software inteiro saiu do catálogo. O `update` o pula, e o `remove` ainda funciona. Não entra num `list` com `--kind`. |
| `update available, revoked` | A versão instalada foi revogada, e o próximo `update` a troca, mesmo fixada. |
| `unavailable` | Nenhuma versão serve para esta máquina (sem download para ela, ou limitada pelo campo `os`). |

Em terminal, a cor separa os estados:

| Cor | Estados |
|---|---|
| Verde | `ok` |
| Ciano | `update available` e `downgrade available`: o `mb software update` resolve |
| Amarelo | `outdated, installed outside mb`, `missing <software>`, `version not in catalog` e `not in catalog`: pede a sua atenção |
| Vermelho | `revoked`: a versão instalada foi revogada |
| Cinza | `unavailable` |
| Sem cor | `not installed`, `needs sudo`, `installed outside mb` e `newer, installed outside mb` |

Na coluna `INSTALLED`, a versão de uma cópia instalada por fora sai apagada, para separar do que o plugin instalou. Em pipe ou com `NO_COLOR`, tudo sai sem cor. Em terminal que aceita links, o nome abre o site do software.

## Lista em JSON

`mb software list --json` imprime um array, com um objeto por software (`[]` se não sobrar nenhum):

| Campo | Valor |
|---|---|
| `name`, `description`, `kind`, `homepage` | Os do catálogo. `homepage` é `null` se não houver. Num software que saiu do catálogo, `description`, `kind` e `recommended` vêm vazios (`""`). |
| `recommended` | A versão recomendada para esta máquina. |
| `version` | A versão instalada, ou `null` se não está instalado ou se a versão não é conhecida. |
| `installed_by` | `mb` (este plugin), `outside` (de outro jeito) ou `null` (não instalado). Use este campo, e não o `version`, para saber se está instalado. |
| `location` | Onde está a cópia instalada por fora; `null` nos demais. |
| `pinned` | `true` se a versão está fixada. |
| `outdated` | `true` se entra no `--outdated`. |
| `hidden` | `true` se o software é oculto. |
| `update_only` | `true` se o plugin só atualiza o software, sem instalar. |
| `companions` | Os complementos: um array de `{"name", "installed"}`, vazio se não houver. |
| `status` | O texto da coluna `STATUS`, para mostrar a uma pessoa. Pode mudar de redação: em script, use os outros campos. |

```sh
mb software list --outdated --json | mbkit json query -r '.[].name'
```

## Info em JSON

`mb software info <software> --json` imprime um objeto com os mesmos campos de um item da [lista em JSON](#lista-em-json), mais estes:

| Campo | Valor |
|---|---|
| `scope` | `user` ou `system`, na versão recomendada. |
| `source` | De onde vem a versão recomendada (`github`, `url`, `apt`, `brew` ou `uv`); `""` se nenhuma serve para esta máquina. |
| `versions` | As versões do catálogo, da mais antiga para a mais nova: um array de `{"version", "source", "recommended", "installed", "revoked", "unsupported"}`. `installed` marca a que o plugin registrou, e `unsupported` traz o motivo de a versão não servir para esta máquina, ou `null`. |

Com `--json`, o nome é obrigatório: sem ele, sai com `1`, sem abrir a lista.

```sh
mb software info jq --json | mbkit json query -r '.versions[] | select(.unsupported == null) | .version'
```

## Cópia instalada por fora

O plugin só altera o que foi instalado de outro jeito em dois casos: um pacote `.deb` do sistema, que ele [atualiza](#atualizar-uma-cópia-de-fora), e um comando solto em `~/.local/bin`, que ele [assume](#comando-solto-em-localbin). Ao rodar `mb software install` num software que já está na máquina por fora:

| Onde está a cópia | O que acontece |
|---|---|
| Flatpak, snap, `/usr/bin`, `/Applications`, `~/.nvm` | O `install` pergunta antes de baixar, porque ficariam duas cópias. `--yes` pula a pergunta. |
| Arquivo comum em `~/.local/bin` | Não pergunta: o plugin assume a cópia e a troca pela recomendada, se estiver mais antiga (veja [Comando solto](#comando-solto-em-localbin)). |
| Link em `~/.local/bin`, ou `~/Applications` | O `install` para antes de baixar e pede para mover o que está lá. `--yes` não muda isso. |
| Pacote `.deb` de um software com escopo `system` | Não pergunta: o `apt-get` atua sobre o mesmo pacote, sem segunda cópia. |

- Responder não sai com `1`, e <kbd>Esc</kbd> com `130`, sem instalar nada. Sem terminal ou com `--no-interactive`, é erro (`1`), a menos que tenha `--yes`.
- Com duas cópias, cada uma é atualizada pela ferramenta que a instalou, e o `list` passa a mostrar só a do plugin. Se for um comando, vale a que vier primeiro no `PATH`.
- Para trocar em vez de duplicar, remova antes a cópia antiga pela ferramenta que a instalou (`flatpak uninstall`, por exemplo).

### Atualizar uma cópia de fora

`mb software update <software>` também serve para um software que o plugin não instalou, se a cópia for um comando solto em `~/.local/bin` ou um pacote `.deb` do sistema que o catálogo também instale por `.deb`. O `.deb` vale para qualquer escopo no catálogo: `docker-desktop` e `psql` (`system`), `vscode`, `dbeaver`, `bruno`, `mockoon` e `redis-cli` (`user`):

| A cópia de fora | O que o `update <software>` faz |
|---|---|
| Pacote `.deb` do sistema, mais antigo que a recomendada | Atualiza com `sudo` e passa a registrar o software como do plugin. |
| Pacote `.deb` do sistema, na mesma versão | Só registra o software como do plugin, sem baixar nada nem pedir `sudo`. `--force` também reinstala. |
| Pacote `.deb` do sistema, mais novo | Só registra, mesmo com `--force`. |
| [Comando solto](#comando-solto-em-localbin) em `~/.local/bin` | Atualiza e passa a registrar o software como do plugin, sem `sudo`. |
| Qualquer outra (Flatpak, snap, `brew`, `.app`, à mão) | Recusa com `1`: seria uma segunda cópia. Atualize pela ferramenta que a instalou. |

Sobre os pacotes `.deb`:

- O pacote continua sendo do sistema, e cada atualização dele pede `sudo`, mesmo que o catálogo instale o software em espaço de usuário para quem não o tem.
- Se a versão nova obrigasse o `apt-get` a remover outro pacote da máquina, a atualização falha e nada muda (`--no-remove`). Pode acontecer com o `redis-cli` em quem tem o `redis-server` do Ubuntu.
- Depois de assumido, o software aparece no `list` como instalado pelo plugin e entra no `update` sem nome.
- O `remove` de um pacote que já estava na máquina só esquece o registro (`psql is no longer managed by mb, package postgresql-client-16 left in place`). O pacote continua instalado. Isso vale também para quem usou o `install`.
- O `list` e o `info` só mostram esses pacotes (`installed outside mb`), sem registrar nenhum. O `update` sem nome registra os que já estão em dia ou mais novos.
- Registrado, o pacote passa a ser atualizado pelo `update` sem nome, sem a pergunta abaixo.
- O `remove` desfaz o registro, e o `update` sem nome não o refaz enquanto o pacote estiver em dia. Desatualizado, ele entra na pergunta abaixo. Para voltar, use `mb software update <software>`.
- Se o `apt` atualizar um pacote registrado, o `list` mostra a versão que está na máquina, e o `update` só acerta o registro.
- Versão que o catálogo revogou conta como desatualizada, mesmo mais nova: o `update` a troca pela recomendada.
- O `update` sem nome procura ainda os desatualizados que não estão registrados. Se houver, mostra quais são e pergunta uma vez, antes de atualizar qualquer software:

  ```console
  $ mb software update
  These system packages were installed outside mb, are outdated and need sudo:
    docker-desktop  4.98.0-245422 -> 4.99.0

  Update them too?
  ```

  Sim atualiza e registra todos. Não deixa como estão, e a pergunta volta no próximo `update`. <kbd>Esc</kbd> sai com `130`, sem atualizar nada. Sem terminal ou com `--no-interactive`, eles não são atualizados, e um aviso traz o comando de cada um.
- A comparação usa só os números da versão, como no `list`: `16.16-0ubuntu0.24.04.0` e `16.16-0ubuntu0.24.04.1` contam como iguais.

### Comando solto em `~/.local/bin`

Vários instaladores deixam o executável direto em `~/.local/bin`, o mesmo lugar em que o plugin cria os links dele. É o caso do `uv` do instalador oficial e do `jq` baixado à mão. O plugin trata essa cópia como sua:

| Comando | O que faz |
|---|---|
| `list` e `info` | Só mostram a cópia, como `installed outside mb`. |
| `update` e `install` | Baixam e conferem a recomendada, e só então trocam os arquivos pelos links do plugin. Se algo falhar, os arquivos antigos ficam como estavam. Cópia em dia ou mais nova só é registrada. O `update` sem nome registra todas e avisa (`Now managed by mb: jq, uv`). |
| `remove` | Só age numa cópia já registrada. **Apaga os arquivos**, mesmo que ainda sejam os originais. Nesse caso, antes mostra quais são e pergunta. `--yes` pula a pergunta. |

Só vale quando todas estas condições são verdadeiras:

- Os comandos do software em `~/.local/bin` são arquivos comuns. Um link pertence a outro instalador, como o do `jetbrains-toolbox` ou o `pipx`, e fica como está. A exceção é o software com [pasta compartilhada](#pasta-compartilhada-com-o-instalador-oficial), como o `claude-code`.
- O arquivo responde com a versão dele.
- O catálogo instala o software por download (`source: github` ou `url`), na sua pasta pessoal. O `poetry`, que vem pelo `uv`, fica de fora.

Depois que o plugin trocar os arquivos, atualize só por ele. Um atualizador próprio, como o `uv self update`, pode escrever por cima dos links, e a próxima instalação para e pede para mover o arquivo.

### Pasta compartilhada com o instalador oficial

O `claude-code` fica onde o instalador oficial da Anthropic o coloca: cada versão é um arquivo em `~/.local/share/claude/versions/`, e `~/.local/bin/claude` é um link para uma delas. O plugin usa essa mesma pasta, então a cópia que você já tem e a do plugin são a mesma.

| Comando | O que faz |
|---|---|
| `list` e `info` | Só mostram a cópia do instalador oficial, como `installed outside mb`. |
| `update` e `install` | Baixam e conferem a recomendada, guardam ao lado das outras e trocam o link. As versões que o plugin não instalou ficam. |
| `remove` | Só age numa cópia já registrada. **Apaga o link e todas as versões da pasta.** Se alguma não foi instalada pelo plugin, antes mostra os arquivos e pergunta. `--yes` pula a pergunta. Configurações e conversas, em `~/.claude`, ficam. |

A atualização automática do próprio software continua funcionando: o `list` mostra a versão que está no link, e uma mais nova que a do catálogo é mantida.

## O que o `remove` apaga

O `mb software remove <software>` apaga o que o plugin instalou e mantém a sua configuração e os seus dados. Se você instalar de novo, o software volta como estava configurado.

| Apaga | Mantém |
|---|---|
| A pasta do software em `~/.local/opt` (ou as versões na [pasta compartilhada](#pasta-compartilhada-com-o-instalador-oficial)), os links em `~/.local/bin`, o atalho no menu e o `.app` em `~/Applications` | Configuração e dados na sua pasta pessoal, como `~/.config/...` e as versões do Node em `~/.nvm` |
| O pacote `.deb`, com `sudo dpkg -r`, ou a fórmula do `brew` | A configuração do pacote em `/etc` |
| O que os [comandos de configuração](#comandos-de-configuração) criaram, se o catálogo declara como desfazer e você aceita na pergunta | O pacote `.deb` ou a fórmula do `brew` que já estava na máquina antes do plugin: só o registro sai |

Para apagar também a configuração e os dados, remova esses arquivos à mão. O instalador `.pkg` do macOS é exceção: o `remove` recusa, e a remoção é toda manual.

## Complementos

Alguns softwares precisam de outro para funcionar. O `podman-desktop`, por exemplo, é só a interface: quem roda os containers é o `podman`. No catálogo, o `podman` é um **complemento** do `podman-desktop`.

O complemento é um software comum: aparece no `list` e aceita `install`, `update` e `remove` pelo próprio nome. A diferença é que ele acompanha o principal:

```console
$ mb software install podman-desktop
podman-desktop works with podman. Install it too?
```

| Comando | Ordem | O que faz com os complementos |
|---|---|---|
| `install <software>` | complementos, depois o principal | Pergunta se instala os que faltam. |
| `update <software>` | complementos, depois o principal | Atualiza os que o plugin instalou e avisa dos que faltam. |
| `update` (todos) | alfabética | Trata cada software instalado por si. |
| `remove <software>` | o principal, depois os complementos | Pergunta se remove os que vieram junto. |

O que decidir na pergunta:

| Resposta | `install` | `remove` |
|---|---|---|
| Sim, ou `--with-companions` | Instala tudo. | Remove tudo. |
| Não | Instala só o principal. | Remove só o principal. |
| `--yes`, ou sem terminal | Instala só o principal e avisa do que falta. | Remove só o principal e avisa do que ficou. |
| <kbd>Esc</kbd> | Não instala nada. | Não remove nada. |

**Quando algo falha**, o comando para e sai com `1`:

- No `install` e no `update`, se um complemento falha, o principal não é instalado nem atualizado. O que já terminou fica: rode o comando de novo para continuar.
- No `remove`, se o principal não pode ser removido, os complementos ficam, porque ele ainda os usa.

**Quais complementos o `remove` oferece:** só os que vieram junto, pela pergunta ou por `--with-companions`, e que nenhum outro software instalado pelo plugin usa. O que você instalou pelo nome fica.

**Versão fixada e cópia por fora:** complemento fixado continua fixado, mesmo com `update --force`, que só vale para o software pedido. Cópia instalada por fora conta como instalada e nunca é alterada.

**Como ver:** o `list` mostra `ok, missing podman` quando falta um. O `info` mostra os dois lados:

```console
$ mb software info podman-desktop
...
Companions:   podman 4.9.3+ds1-1ubuntu0.2 (needs sudo)

$ mb software info podman
...
Companion of: podman-desktop
```

## Senha do `sudo`

Só os softwares de escopo `system` e os pacotes `.deb` do sistema pedem `sudo`. O plugin descobre quais são antes de mudar qualquer coisa, e pede a senha uma vez, no início:

```console
$ mb software update
These need sudo:
  docker-desktop  4.99.0-245822 -> 4.103.0

Update it too?
```

| Resposta | O que acontece |
|---|---|
| Sim (já vem marcada) | Pede a senha e atualiza todos. |
| Não | Pula só os que precisam de `sudo` e atualiza os demais. Os pulados aparecem como `skipped (needs sudo)`, e o comando sai com `0`. |
| <kbd>Esc</kbd> | Cancela com `130`, sem atualizar nada. |

- Sem senha válida, os que precisam de `sudo` falham, os demais seguem e o comando sai com `1`.
- `install` e `remove` com vários softwares escolhidos fazem a mesma pergunta, se algum deles não precisar de `sudo`. `--yes` pula a pergunta, não a senha.
- Com um software só, não há pergunta: a senha vem antes do download.
- Sem terminal ou com `--no-interactive`, não há pergunta: eles são atualizados se o `sudo` já estiver liberado.
- O `sudo` guarda a senha por um tempo, em geral 15 minutos. Se ele vencer durante um download longo, a senha é pedida de novo.

## Comandos de configuração

Alguns softwares precisam de um passo a mais, como criar a máquina virtual do `podman` no macOS ou o atalho do `postman` no menu do Ubuntu. O catálogo declara esses comandos, e o plugin diz o que eles fazem e pergunta antes de rodar. A opção "sim" já vem marcada:

```console
$ mb software install podman

podman has a setup step:
  after install: Create and start the virtual machine that runs the containers
    /opt/podman/bin/podman machine init --now

Run it?
```

| Resposta | O que acontece |
|---|---|
| Sim, ou `--with-setup` | Roda os comandos nos momentos indicados. |
| Não, ou `--without-setup` | Instala, atualiza ou remove sem os comandos. |
| `--yes`, ou sem terminal | O mesmo que sim. |
| <kbd>Esc</kbd> | Cancela, sem mudar nada. |

- Um comando longo, como um script, não aparece na pergunta: ela traz a descrição e indica o `mb software info <software>`, que mostra o texto inteiro.
- O catálogo pode dispensar a pergunta de um software (`ask: false`). Os comandos rodam direto, e o `--without-setup` continua valendo.
- A pergunta vem antes de qualquer download ou mudança. Só no `update <software>` com complementos ela vem na vez de cada um.
- Se um comando **anterior** falha, o software não é instalado, atualizado nem removido. Se um **posterior** falha, a operação não é desfeita. Nos dois casos, o comando sai com `1`; no segundo, a mensagem traz o que falta rodar.
- O `mb software info <software>` mostra os comandos em `Setup`, para rodar à mão quando quiser.
- `install` de um software já instalado, em outra versão, usa os comandos de atualização. Reinstalar a mesma versão não roda nenhum.
- O `remove` que o plugin recusa (`.pkg`) não roda nenhum.

## Versão fixada (pin)

Fixar é escolher uma versão e ficar nela: o `update` pula o software até você soltar. Serve para quando um projeto precisa de uma versão que não é a recomendada.

| Para | Rode |
|---|---|
| Fixar | `mb software install jq --version 1.8.1` (também fixa se essa versão já está instalada) |
| Ver o que está fixado | `mb software list --installed` (estado `ok, pinned`) |
| Soltar e ir para a recomendada | `mb software update --force jq` |

- Num software fixado, o `update` responde `skipped jq (pinned to 1.8.1)`.
- `mb software install jq`, sem `--version`, também leva para a recomendada e solta. Se a versão fixada já é a recomendada, nada muda e ela continua fixada.
- `mb software update --force`, sem nome, reinstala tudo e solta **todos** os fixados.
- Versão revogada no catálogo é trocada no próximo `update`, mesmo fixada.
- Versão que só saiu do catálogo continua instalada e fixada: o `list` mostra `version not in catalog, pinned`. Depois de sair dela, não dá para instalar de novo.

## Onde instala

Tudo na pasta da pessoa, sem `sudo`:

| O quê | Onde |
|---|---|
| Arquivos de cada versão | `~/.local/opt/<software>/<versão>/` |
| Arquivos de cada versão, com `versions_dir` no catálogo | `~/.local/share/claude/versions/<versão>`, no caso do `claude-code` |
| Comandos (links) | `~/.local/bin/<comando>` |
| Apps do macOS (`.dmg`, ou `.zip` com `app`) | `~/Applications/<App>.app` |
| Atalhos de app Linux (`.desktop`) | `~/.local/share/applications/<software>-<arquivo>.desktop` |
| Atalho e ícone criados por [comando de configuração](#comandos-de-configuração) | `~/.local/share/applications/<software>.desktop` e `~/.local/share/icons/` |
| Carga dos softwares com `init` | `shell/<software>.sh` e `init.sh` na pasta de dados do plugin (`MB_PLUGIN_DATA`) |
| Estado (o que foi instalado, versão, fixada ou não) | `state.json` na pasta de dados do plugin (`MB_PLUGIN_DATA`) |

- Garanta que `~/.local/bin` está no `PATH`.
- Depois de uma atualização, a versão anterior fica guardada ao lado e as mais antigas são apagadas.
- `~/.local/opt` e `~/Applications` precisam estar no mesmo sistema de arquivos: o app do `.dmg` ou do `.zip` é movido, não copiado.
- Nome de comando que já existe em `~/.local/bin` e não é de um software deste plugin não é sobrescrito: a instalação para antes de baixar. As exceções são o [comando solto](#comando-solto-em-localbin) do próprio software e o link para a [pasta compartilhada](#pasta-compartilhada-com-o-instalador-oficial) dele. Sem registro do software no estado, nem um link que aponta para `~/.local/opt/<software>` conta como do plugin.
- Uma pasta `~/.local/opt/<software>` com conteúdo, de um software que o plugin não registrou (por exemplo, uma instalação feita à mão), não é tocada: a instalação para antes de baixar e pede para mover a pasta.
- Um `.app` que já está em `~/Applications` e não foi instalado por este plugin não é substituído.
- Um atalho `.desktop` com o nome que o pacote criaria, mas que não está no registro do software, não é sobrescrito. Os nomes vêm do próprio `.deb`, então essa recusa acontece depois do download, antes de qualquer mudança.

## Segurança

- Todo download de `github` ou `url` exige `sha256`, e o arquivo é conferido antes de qualquer outra coisa tocar nele; divergência cancela a instalação. O `verify` é só uma conferência a mais: ele lê o que o arquivo diz de si mesmo (e o `verify: command` chega a executá-lo), então não prova quem o fez. `apt` e `brew` não levam `sha256` porque têm integridade própria e assinada (o índice do apt, o `sha256` das bottles do brew). `uv` também não leva: o pacote vem do PyPI, ou do índice que a pessoa definiu em `UV_DEFAULT_INDEX` ou `UV_INDEX_URL` (um mirror, por exemplo), e o `uv` confere os hashes que o índice publica, mas nada no catálogo fixa esses hashes nem as dependências do pacote. É uma confiança nesse índice, decidida para ferramentas Python sem binário próprio.
- Escopo `system` (`.deb` ou `.pkg` instalado para todos, com `sudo`) segue a mesma regra. Sem `scope` no catálogo, vale `user`.
- Só `https`, inclusive nos redirecionamentos.
- O download vai para uma pasta privada em `/tmp/mb-software-*` (modo `0700`) e ela é apagada ao fim: com sucesso, erro, Ctrl+C ou terminal fechado (`SIGINT`, `SIGTERM`, `SIGHUP`, `SIGQUIT`).
- Instalar é tudo ou nada: falha deixa a versão anterior como estava.
- O `.deb` de escopo `user` é extraído na pasta da pessoa (`dpkg-deb -x`), sem `dpkg -i` e sem `sudo`. O `bin` do catálogo precisa apontar para o arquivo real: link absoluto do pacote é recusado.
- `setup` pode rodar qualquer programa da máquina, com as permissões da pessoa. A pergunta diz o que ele faz e mostra o comando, se couber numa linha; o texto inteiro fica no `mb software info`. Com `--yes`, sem terminal ou com `ask: false` no catálogo, ele roda sem pergunta. A proteção é a revisão do catálogo no PR e o `mb`, que recusa rodar um plugin instalado com arquivo alterado (não vale para uma pasta vinculada com `make link`). Veja [Declarar configuração](#declarar-configuração).
- `verify` roda um comando fixo do plugin (a versão do binário, `dpkg-deb -f`, `brew list`, `defaults read`). O catálogo só escolhe o tipo e os argumentos do `--version`.
- Versão com `revoked: true` não instala e é trocada no próximo `update`.

### Confirmação

- Só o `remove` é `destructive` no manifest, então só ele passa pela confirmação do `mb` (`--yes` pula). O que é escolhido na lista passa por uma segunda, com os nomes (veja [Escolher vários](#escolher-vários)).
- O `update --force` não pede confirmação, e isso é um desvio deliberado da especificação, que pedia confirmação também para `--force`. O `destructive` do `mb` vale por comando, não por flag, e a decisão foi não criar um comando à parte. O `--force` reinstala a versão recomendada (aprovada) de cada software e tira a fixação de quem estava fixado; não apaga dado da pessoa.

## Como homologar um software

1. Escolha uma versão e um download oficial do fabricante (release do GitHub ou domínio do próprio fabricante), por `https`.
2. Para cada arquivo (cada plataforma), gere o hash pelo próprio plugin, que baixa como o `install` baixa:

       make catalog-hash URL=https://github.com/jqlang/jq/releases/download/jq-1.8.2/jq-linux-amd64

   Saída: `<sha256>  <url>`. Na raiz do repositório o mesmo alvo existe e delega para o plugin.
3. Confira o hash contra o que o fabricante publica (`checksums.txt`, `sha256sum.txt`, arquivo `.sha256` ou o `digest` do asset no GitHub). Se não bater, pare e investigue. Se o fabricante não publica nada para conferir, registre isso na revisão do PR.
4. Crie `catalog/<pasta>/<software>.yaml` (o nome do arquivo é igual ao campo `name`) ou acrescente a versão nova em `versions` e mude `recommended`. Para tirar uma versão de circulação, marque `revoked: true`; ela não pode ser a recomendada. Não apague a versão do arquivo por motivo de segurança: quem a fixou continuaria nela, porque o `update` só ignora a fixação de versão revogada.
5. Rode `make catalog-check` na pasta do plugin (o teste `TestShippedCatalogIsValid` valida a pasta `catalog/` inteira) e `make validate` na raiz. O `make release`, que o CI roda antes de criar a tag, roda o `catalog-check` primeiro: um catálogo inválido nunca chega a uma tag.
6. Suba o `version` em `manifest.yaml`: toda mudança em qualquer arquivo do plugin, catálogo incluso, sobe a versão; o `make validate` falha sem isso.
7. Instale numa máquina de teste (`HOME` e `MB_PLUGIN_DATA` temporários servem) com `mb software install <software>` e `mb software remove <software>`.

## Formato do catálogo

Um arquivo `catalog/<pasta>/<software>.yaml` por software. A pasta só organiza os arquivos (veja [Pastas](catalog/README.md#pastas)): o nome do software é único no catálogo todo. Campo desconhecido é erro.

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
| `versions_dir` | Opcional: a pasta em que o instalador oficial guarda cada versão como um arquivo com o nome dela (`~/.local/share/claude/versions`). O plugin instala ali, no lugar de `~/.local/opt`, e assume a cópia que o instalador oficial deixou. Fica dois ou mais níveis abaixo de `~/.local/share/`. Exige `format: binary`, escopo `user` e versões em números (`1.2.3`). Veja [Pasta compartilhada](#pasta-compartilhada-com-o-instalador-oficial). |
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

### Versão do sistema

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

### Declarar complementos

```yaml
name: podman-desktop
companions: [podman]
```

- Use quando o software não funciona, ou perde a função principal, sem o outro. Para uma simples sugestão, prefira a documentação.
- Cada nome precisa existir no catálogo, sem repetição. Um complemento não pode ter complementos.
- A versão instalada do complemento é a recomendada dele. Não dá para pedir outra.
- Um complemento sem versão para a máquina é ignorado: não há pergunta, e o principal é instalado.
- Se o complemento não faz sentido sozinho, marque-o com `hidden: true`.

### Declarar configuração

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
- Evite `sudo` e editar o `~/.zshrc`: prefira escrever a instrução em [Limites conhecidos](#limites-conhecidos).

### Por versão ou por plataforma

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

## Limites conhecidos

- **`bin` de `deb` e `apt`:** aponte para o arquivo real. Um link absoluto do pacote (por exemplo `usr/bin/code`, que aponta para `/usr/share/code/code`) é recusado.
- **`apt`:** só oferece as versões que o repositório da máquina tem; `--version` de outra não instala. Versão com época do Debian (`1:2.3`) não é suportada.
- **`installed outside mb`:** é um indício. O plugin procura no `PATH` o comando com o nome exato do `bin` (o `postman`, do Postman CLI, não conta como o app `Postman`), o `.app` em `/Applications` e `~/Applications`, a pasta da ferramenta com `init` (`~/.nvm`) e, no escopo `system` do Linux, o pacote do `dpkg` com o nome que está no arquivo da `url` (`<pacote>_<versão>_<arch>.deb`) ou, sem ele, com o nome do software. Se não achar, procura o ID `flatpak` do catálogo no `flatpak list`. Cópia em outro lugar não é achada, e outro programa com o mesmo nome de comando conta como o software. A versão vem do `dpkg`, do `flatpak`, do `snap`, do `Info.plist` do `.app` ou, só nos softwares com `verify.type: command` ou `version_command` no catálogo, de rodar o comando que eles indicam, por até 2 segundos. Nos demais, fica `-`.
- **`brew`:** não instala versão arbitrária. O `update` só funciona quando a versão mais nova do brew é a do catálogo, e pode precisar de um `brew update` antes (o plugin roda o brew sem auto-update). Se o catálogo troca um software entre `brew` e download, o `install` e o `update` recusam e pedem `mb software remove <software>` antes, para nada da instalação antiga ficar para trás.
- **`.pkg`:** o `remove` não desinstala. Ele recusa, com a mensagem de que a remoção é manual, e o registro fica.
- **`.dmg` e `.zip` com `app`:** `~/.local/opt` e `~/Applications` no mesmo sistema de arquivos (veja acima).
- **`update --force`:** não passa pela confirmação do `mb` (veja [Confirmação](#confirmação)).
- **Escopo `system`:** só `.deb` e `.pkg`, sempre com `sha256`, e pede `sudo`. Se a conta não tem administrador, o comando diz isso e nada muda. Se o `.deb` novo conflita com um pacote da máquina, a instalação falha e nada muda (`--no-remove`): o plugin nunca remove o outro pacote.
- **`remove` de escopo `system`:** roda `sudo dpkg -r <pacote>`, menos se o pacote já estava na máquina antes do plugin: aí só esquece o registro. Se outro pacote depende dele, o `dpkg` recusa, nada é removido e o registro fica; o plugin nunca remove os dependentes.
- **`docker-cli`:** é só o cliente, o comando `docker`. Ele não roda containers sozinho: precisa de um Docker Engine, na máquina (o `docker-engine`, ou o que vem no `docker-desktop`) ou remoto (`docker context`). Os dois o trazem como complemento no Linux, então ele fica oculto no `list` enquanto não está instalado; `mb software install docker-cli` continua funcionando. No Ubuntu 24.04 e 26.04 é o pacote oficial `docker-ce-cli`, de escopo `system`. No macOS e em outros Linux é a fórmula `docker` do brew, que precisa do Homebrew instalado. O `docker buildx` e o `docker compose` são pacotes à parte: no Ubuntu, o `apt-get` só os traz junto se a máquina tem o repositório apt da Docker; no brew, são as fórmulas `docker-buildx` e `docker-compose`. O pacote conflita com o `docker.io` do Ubuntu: com ele instalado, a instalação falha e nada muda.
- **`docker-desktop`:** é o Docker Desktop, com escopo `user` no macOS (`.dmg`) e `system` no Linux (`.deb`, só amd64). O `.deb` depende do pacote `docker-ce-cli`, que não está no repositório do Ubuntu. No Ubuntu 24.04 e 26.04, o complemento `docker-cli` o instala. Em outra versão do Ubuntu, responda não ao complemento (o do brew não atende o `.deb`). Nela, ou sem o complemento, configure antes o [repositório apt da Docker](https://docs.docker.com/engine/install/ubuntu/#install-using-the-repository); se não, o `apt-get` recusa e nada muda. Depois de atualizar, o `update` fecha e reabre o Docker Desktop, se ele estiver aberto, porque a versão antiga continuaria rodando. Isso para os containers em execução, então ele pergunta antes; com `--yes`, sem terminal ou com `--no-interactive`, reinicia sem perguntar. Para não reiniciar, use `--without-setup`.
- **`docker-engine`:** é o serviço que roda os containers sem o Docker Desktop. Só no Ubuntu 24.04 e 26.04, com o pacote oficial `docker-ce`, de escopo `system`; em outras máquinas, fica `unavailable`.
  - Aceite os complementos `containerd` e `docker-cli`, os dois ocultos no `list`. O pacote depende dos dois, e o Ubuntu não os tem: sem eles e sem o [repositório apt da Docker](https://docs.docker.com/engine/install/ubuntu/#install-using-the-repository), o `apt-get` recusa. Com `--yes` ou sem terminal, use `--with-companions`.
  - O pacote conflita com o `docker.io`, o `containerd` e o `runc` do Ubuntu: com um deles instalado, a instalação falha e nada é removido.
  - O serviço liga sozinho, e só o `root` o usa. Para rodar `docker` sem `sudo`, a pessoa entra no grupo `docker` (`sudo usermod -aG docker "$USER"`, e uma sessão nova). Quem está nesse grupo tem, na prática, poder de `root` na máquina, então o plugin não faz isso.
  - Com o `docker-desktop` também instalado, são dois engines separados, cada um com as próprias imagens e containers. O `docker context ls` mostra qual está em uso, e o `docker context use` troca.
  - Atualizar reinicia o serviço, o que para os containers em execução. O `remove` mantém as imagens e os containers em `/var/lib/docker`.
- **`google-chrome` e `1password`:** só atualizam a cópia que já está na máquina (`update_only`), e só no Linux, no `.deb`; o `1password` só em amd64, porque não há `.deb` para arm64. Se a máquina tem o repositório apt do fabricante, o `apt upgrade` também os atualiza. Versão mais nova que a do catálogo é mantida. Feche e abra o app depois de atualizar.
- **`claude-desktop`:** só Linux (beta), escopo `system`. O pacote registra o repositório apt da Anthropic, e daí em diante o `apt upgrade` também o atualiza. Se o sistema já tem uma versão mais nova que a do catálogo, o `update` a mantém; `--force` ou `--version` voltam para a do catálogo. No macOS o único download é um endereço sem versão, que não dá para fixar com `sha256`.
- **`claude-code`:** o binário se atualiza sozinho, na mesma [pasta](#pasta-compartilhada-com-o-instalador-oficial) que o plugin usa, e pode passar da versão do catálogo ou de uma versão fixada. Para o plugin controlar a versão, use `DISABLE_AUTOUPDATER=1`. A cópia do pacote `apt` (`/usr/bin/claude`) é outra, e o plugin não mexe nela.
- **`jetbrains-toolbox`:** o app se atualiza sozinho, e o `list` continua mostrando a versão que o plugin instalou. Para o plugin controlar a versão, desligue a atualização automática nas configurações do app. No Linux, é o próprio app que cria o atalho no menu, na primeira vez que abre (rode `jetbrains-toolbox`). O `remove` não apaga esse atalho, nem as IDEs e os dados em `~/.local/share/JetBrains`.
- **`podman`:** escopo `system`, e a versão depende da máquina, porque o projeto não publica o Podman pronto para Linux (só um cliente remoto) nem o Podman 6 para Mac Intel:

  | Máquina | Versão |
  |---|---|
  | macOS com Apple Silicon | `6.2.1` |
  | macOS com Intel | `5.8.11` |
  | Ubuntu 26.04 | `5.7.0+ds2-3build1`, o pacote do próprio Ubuntu |
  | Ubuntu 24.04 | `4.9.3+ds1-1ubuntu0.2`, o pacote do próprio Ubuntu |

  Em outras versões do Ubuntu, fica `unavailable`. No Ubuntu, o `apt-get` baixa as dependências do repositório da máquina, e o `apt upgrade` também atualiza o pacote. No macOS, os containers rodam numa máquina virtual, que o `install` oferece criar e iniciar (`podman machine init --now`, veja [Comandos de configuração](#comandos-de-configuração)). Um terminal aberto antes da instalação ainda não acha o `podman`: abra outro. O instalador é `.pkg`, então o `remove` não o desinstala nem apaga a máquina virtual. Lá, uma cópia instalada por fora (`brew`) não é reconhecida: o `list` mostra o `podman` como não instalado, e o `install` não pergunta antes.
- **`flameshot`:** no Linux, só amd64 (AppImage), sem `sudo`. O AppImage precisa do FUSE, que o Ubuntu Desktop já tem. Para capturar com uma tecla, associe `flameshot gui` a ela nas configurações do sistema.
- **`psql` e `mysql`:** só o cliente. No Ubuntu, são os pacotes do próprio Ubuntu, com escopo `system`, porque os projetos não publicam um cliente pronto que sirva para as duas arquiteturas. No macOS (14 ou mais novo), vêm do pacote completo do servidor, em espaço de usuário: o download é grande, mas o único comando que o plugin deixa no `PATH` é o cliente.

  | Máquina | `psql` | `mysql` |
  |---|---|---|
  | macOS com Apple Silicon | `19.0` | `8.4.13.1` |
  | macOS com Intel | `19.0` | `8.4.11` |
  | Ubuntu 26.04 | `18.7-0ubuntu0.26.04.1` | `8.4.13.1-0ubuntu0.26.04.1` |
  | Ubuntu 24.04 | `16.16-0ubuntu0.24.04.1` | `8.0.46-0ubuntu0.24.04.6` |

  Em outras versões do Ubuntu, ficam `unavailable`. O `apt upgrade` também atualiza esses pacotes.
- **`redis-cli`:** no Ubuntu 24.04 ou mais novo, é o pacote oficial da Redis, em espaço de usuário, só com o `redis-cli`. No macOS, é a fórmula `redis` do brew, que traz também o servidor, sem iniciá-lo.
- **`podman-desktop`:** é só a interface. No Ubuntu, ele precisa do `podman`, que o `install` oferece como [complemento](#complementos).
- **Atalho no menu de `flameshot`, `podman-desktop` e `postman` (Linux):** o plugin só copia sozinho o atalho de um `.deb`. Nesses três, o `install` o cria com um [comando de configuração](#comandos-de-configuração), sem perguntar. Para não criar, use `--without-setup`. Quem recusou abre o app pelo terminal. O `update` não cria o atalho: para tê-lo depois, remova e instale de novo. O do `podman-desktop` tem ícone genérico.
- **Software com `init` (`nvm`):** o plugin nunca edita `~/.zshrc` ou `~/.bashrc`. A primeira instalação avisa, e o `mb software info <software>` mostra, a linha a acrescentar uma vez: `[ -f '<dados>/init.sh' ] && . '<dados>/init.sh'`. A cada instalação, `shell/<software>.sh` passa a apontar para a versão nova, e só shells novos a carregam. Os dados da ferramenta ficam fora da pasta da versão (o `nvm` guarda as versões do Node em `~/.nvm`), então sobrevivem ao `update` e ao `remove`.
- **`source: uv` (`poetry`):** precisa do `uv`, que o `install` oferece como [complemento](#complementos). Sem ele, a instalação para com a dica `mb software install uv`; com ele já instalado, removê-lo não quebra o comando, mas o próximo `update` precisa dele. O ambiente usa um Python que o `uv` gerencia (em `~/.local/share/uv/python`); se esse Python sair (`uv python uninstall`), o comando quebra, e `mb software update --force <software>` refaz o ambiente. As dependências do pacote são resolvidas na hora: duas instalações da mesma versão podem trazer dependências diferentes.
- **`pyenv` e `goenv`:** o plugin instala o comando; os shims ainda pedem a linha de `init` no `~/.zshrc` ou `~/.bashrc` (veja a documentação de cada um).
- **Apps Electron do `.deb` ou `.tar.gz` (`bruno`, `mockoon`, `podman-desktop`, `postman`, `vscode`):** em escopo `user`, o `chrome-sandbox` não ganha `setuid`. Onde o kernel restringe user namespaces (Ubuntu 24.04 ou mais novo), o app pode não abrir.
- **Pasta ou link de antes:** um software sem registro no estado não assume `~/.local/opt/<software>` nem um link que aponta para lá. Se o `state.json` se perdeu, mova a pasta e o link antes de instalar de novo.

## Desenvolvimento

    make test                 # go test ./...
    make catalog-check        # valida a pasta catalog/
    make catalog-hash URL=... # sha256 de um download
    make catalog-outdated     # compara o catálogo com as versões dos fabricantes
    make catalog-update       # troca a versão dos desatualizados no YAML (NAME=... para um só)
    make release              # catalog-check e os binários em bin/ (linux e darwin, amd64 e arm64)

Os comandos do manifest rodam `run/<comando>.sh`, que executa `bin/software-<os>-<arch>`. O comando oculto `binary` lista esses binários nas chaves `<os>/<arch>` do `run`: é isso que diz ao `mb` que eles são gerados pelo CI, então ficam fora da regra de subir a versão e o `mb plugins validate --release` exige os quatro na tag. Não apague esse comando. O `bin/` fica no `.gitignore` e nunca vai para a `main`.

- **Quem instala recebe o binário pronto.** A tag já traz os quatro binários, compilados pelo CI: a pessoa não compila nada nem precisa do Go. Só quem desenvolve compila, com `make link` ou `make build` na raiz, e apenas para a própria máquina.
- **O catálogo não vai dentro do binário.** Os YAMLs ficam em `catalog/`, ao lado dele, e são lidos a cada execução. Com a pasta vinculada (`make link`), a mudança num YAML vale no comando seguinte, sem recompilar; só mudança no código Go pede `make build`. Para quem instalou, o catálogo novo chega com a versão nova do plugin.

Teste de ponta a ponta sem tocar na sua pasta: aponte `HOME` (e `XDG_*`) para uma pasta temporária, rode `mb plugins marketplace link .` na raiz do repositório e use `mb software ...`.
