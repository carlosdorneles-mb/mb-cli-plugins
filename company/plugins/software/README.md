# software

Instala e atualiza os softwares aprovados pela empresa, no Ubuntu e no macOS. O `mb software list` mostra quais são.

Cada software é instalado na sua pasta pessoal, sem `sudo`. Só os de escopo `system`, instalados para todos na máquina, pedem administrador.

## Uso

    mb software list [--all] [--kind <tipo>] [--installed | --missing | --outdated] [--filter | --json]
    mb software info [software] [--json]
    mb software install [software] [--version <versão>] [--with-companions] [--with-setup | --without-setup] [--yes]
    mb software update [software] [--force] [--with-setup | --without-setup]
    mb software remove [software] [--with-companions] [--with-setup | --without-setup] [--yes]

`mb soft` é o mesmo que `mb software`: `mb soft install jq`.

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
| `--kind` | Mostra só um tipo: `cli` ou `app`. Sem o valor (`--kind`), o `mb` pergunta qual, em terminal. |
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
- O catálogo instala o software por download, na sua pasta pessoal. O `poetry`, que vem pelo `uv`, fica de fora.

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
- O catálogo pode dispensar a pergunta de um software. Os comandos rodam direto, e o `--without-setup` continua valendo.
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

Na sua pasta pessoal, menos os de escopo `system`:

| O quê | Onde |
|---|---|
| Arquivos de cada versão | `~/.local/opt/<software>/<versão>/` |
| Arquivos de cada versão do `claude-code` | `~/.local/share/claude/versions/<versão>` |
| Comandos (links) | `~/.local/bin/<comando>` |
| Apps do macOS (`.dmg`, ou `.zip` com `app`) | `~/Applications/<App>.app` |
| Atalhos de app Linux (`.desktop`) | `~/.local/share/applications/<software>-<arquivo>.desktop` |
| Atalho e ícone criados por [comando de configuração](#comandos-de-configuração) | `~/.local/share/applications/<software>.desktop` e `~/.local/share/icons/` |

- Garanta que `~/.local/bin` está no `PATH`.
- Depois de uma atualização, a versão anterior fica guardada ao lado e as mais antigas são apagadas.
- `~/.local/opt` e `~/Applications` precisam estar no mesmo sistema de arquivos: o app do `.dmg` ou do `.zip` é movido, não copiado.
- Nome de comando que já existe em `~/.local/bin` e não é de um software deste plugin não é sobrescrito: a instalação para antes de baixar. As exceções são o [comando solto](#comando-solto-em-localbin) do próprio software e o link para a [pasta compartilhada](#pasta-compartilhada-com-o-instalador-oficial) dele.
- Uma pasta `~/.local/opt/<software>` com conteúdo, de um software que o plugin não registrou (por exemplo, uma instalação feita à mão), não é tocada: a instalação para antes de baixar e pede para mover a pasta.
- Um `.app` que já está em `~/Applications` e não foi instalado por este plugin não é substituído.
- Um atalho `.desktop` com o nome que o pacote criaria, mas que não está no registro do software, não é sobrescrito.

## Segurança

- Todo download é por `https`. O de um arquivo do fabricante é conferido com o `sha256` do catálogo antes de qualquer uso; se não bater, a instalação é cancelada. O que vem por `apt`, `brew` ou `uv` é conferido pela própria ferramenta.
- Instalar é tudo ou nada: uma falha deixa a versão anterior como estava, e o download temporário é apagado.
- Os [comandos de configuração](#comandos-de-configuração) rodam com as suas permissões. Com `--yes`, sem terminal, ou quando o catálogo dispensa a pergunta, rodam sem perguntar. O `mb software info <software>` mostra o texto inteiro, e `--without-setup` os desliga.
- Versão revogada não instala e é trocada no próximo `update`, mesmo fixada.
- O `remove` pede confirmação (`--yes` pula).

## Limites conhecidos

A versão que cada software tem para a sua máquina aparece em `mb software info <software>`.

### Gerais

- **`installed outside mb` é um indício.** O plugin procura o comando no `PATH`, o app em `/Applications` e `~/Applications`, o pacote `.deb` e o Flatpak. Cópia em outro lugar não é achada, e outro programa com o mesmo nome de comando conta como o software. Quando não dá para ler a versão, ela fica `-`.
- **Escopo `system`:** pede `sudo`. Se a conta não tem administrador, o comando diz isso e nada muda. Se o `.deb` novo conflita com um pacote da máquina, a instalação falha e nada muda: o plugin nunca remove o outro pacote.
- **`remove` de escopo `system`:** se outro pacote depende dele, nada é removido, e o software continua registrado.
- **Instalador `.pkg` (macOS):** o `remove` recusa e avisa que a remoção é manual.
- **`apt`:** só instala as versões que o repositório da máquina tem.
- **`brew`:** o `update` só funciona quando a versão mais nova do brew é a do catálogo, e pode precisar de um `brew update` antes. Se o catálogo troca um software entre `brew` e download, o `install` e o `update` pedem `mb software remove <software>` antes.
- **`update --force`:** não pede confirmação. Ele reinstala a versão recomendada e solta a versão fixada; não apaga dados seus.
- **Pasta ou link de antes:** o plugin não assume uma pasta `~/.local/opt/<software>` que ele não registrou, nem um link que aponta para lá. Mova os dois antes de instalar.

### Containers

- **`docker-cli`:** é só o comando `docker`. Para rodar containers, ele precisa de um Docker Engine, na máquina (`docker-engine` ou `docker-desktop`) ou remoto (`docker context`).
  - No Linux, os dois o trazem como [complemento](#complementos), então ele fica oculto no `list` enquanto não está instalado. O `mb software install docker-cli` continua funcionando.
  - No Ubuntu 24.04 e 26.04, é o pacote oficial `docker-ce-cli`, de escopo `system`. No macOS e em outros Linux, é a fórmula `docker` do brew, que precisa do Homebrew instalado.
  - O `docker buildx` e o `docker compose` são pacotes à parte: no Ubuntu, o `apt-get` só os traz junto se a máquina tem o repositório apt da Docker; no brew, são as fórmulas `docker-buildx` e `docker-compose`.
  - O pacote conflita com o `docker.io` do Ubuntu: com ele instalado, a instalação falha e nada muda.
- **`docker-desktop`:** escopo `user` no macOS e `system` no Linux (só amd64).
  - No Ubuntu 24.04 e 26.04, aceite o complemento `docker-cli`: o pacote depende dele. Em outra versão do Ubuntu, responda não ao complemento. Nela, ou sem o complemento, configure antes o [repositório apt da Docker](https://docs.docker.com/engine/install/ubuntu/#install-using-the-repository); se não, a instalação falha e nada muda.
  - Depois de atualizar, o `update` fecha e reabre o Docker Desktop, se ele estiver aberto. Isso para os containers em execução, então ele pergunta antes. Com `--yes`, sem terminal ou com `--no-interactive`, reinicia sem perguntar. Para não reiniciar, use `--without-setup`.
- **`docker-engine`:** roda os containers sem o Docker Desktop. Só no Ubuntu 24.04 e 26.04, com escopo `system`; em outras máquinas, fica `unavailable`.
  - Aceite os complementos `containerd` e `docker-cli`. Sem eles e sem o [repositório apt da Docker](https://docs.docker.com/engine/install/ubuntu/#install-using-the-repository), a instalação falha. Com `--yes` ou sem terminal, use `--with-companions`.
  - O pacote conflita com o `docker.io`, o `containerd` e o `runc` do Ubuntu: com um deles instalado, a instalação falha e nada é removido.
  - O serviço liga sozinho, e só o `root` o usa. Para rodar `docker` sem `sudo`, entre no grupo `docker` (`sudo usermod -aG docker "$USER"`) e abra uma sessão nova. Quem está nesse grupo tem, na prática, poder de `root` na máquina, então o plugin não faz isso.
  - Com o `docker-desktop` também instalado, são dois engines separados, cada um com as próprias imagens e containers. O `docker context ls` mostra qual está em uso, e o `docker context use` troca.
  - Atualizar reinicia o serviço, o que para os containers em execução. O `remove` mantém as imagens e os containers em `/var/lib/docker`.
- **`podman`:** escopo `system`, e a versão depende da máquina. No Ubuntu 24.04 e 26.04, é o pacote do próprio Ubuntu, que o `apt upgrade` também atualiza. Em outras versões do Ubuntu, fica `unavailable`.
  - No macOS, os containers rodam numa máquina virtual, que o `install` oferece criar e iniciar (veja [Comandos de configuração](#comandos-de-configuração)). Um terminal aberto antes da instalação ainda não acha o `podman`: abra outro.
  - No macOS, o `remove` não desinstala o `podman` nem apaga a máquina virtual. Uma cópia instalada pelo `brew` não é reconhecida: o `list` mostra `not installed`, e o `install` não pergunta antes.
- **`podman-desktop`:** é só a interface. No Ubuntu, ele precisa do `podman`, que o `install` oferece como [complemento](#complementos).

### Bancos de dados

- **`psql` e `mysql`:** só o cliente, e a versão depende da máquina. No Ubuntu 24.04 e 26.04, são os pacotes do próprio Ubuntu, com escopo `system`, que o `apt upgrade` também atualiza. Em outras versões do Ubuntu, ficam `unavailable`. No macOS (14 ou mais novo), o download é grande, porque vem do pacote completo do servidor, mas só o cliente fica no `PATH`.
- **`redis-cli`:** no Ubuntu 24.04 ou mais novo, só o `redis-cli`, em espaço de usuário. No macOS, é a fórmula `redis` do brew, que traz também o servidor, sem iniciá-lo.

### Linguagens

- **`nvm`:** o plugin nunca edita `~/.zshrc` ou `~/.bashrc`. A primeira instalação avisa, e o `mb software info nvm` mostra, a linha a acrescentar uma vez. Depois de uma atualização, só terminais novos usam a versão nova. As versões do Node ficam em `~/.nvm` e sobrevivem ao `update` e ao `remove`.
- **`pyenv` e `goenv`:** o plugin instala o comando; os shims ainda pedem a linha de `init` no `~/.zshrc` ou `~/.bashrc` (veja a documentação de cada um).
- **`poetry`:** precisa do `uv`, que o `install` oferece como [complemento](#complementos). Remover o `uv` depois não quebra o comando, mas o próximo `update` precisa dele. O `poetry` usa um Python que o `uv` gerencia; se esse Python sair (`uv python uninstall`), rode `mb software update --force poetry`. Duas instalações da mesma versão podem trazer dependências diferentes.

### Apps e assistentes de IA

- **`google-chrome` e `1password`:** só atualizam a cópia que já está na máquina, e só no Linux, no `.deb` (o `1password`, só em amd64). Se a máquina tem o repositório apt do fabricante, o `apt upgrade` também os atualiza. Versão mais nova que a do catálogo é mantida. Feche e abra o app depois de atualizar.
- **`claude-desktop`:** só Linux (beta), escopo `system`. O pacote registra o repositório apt da Anthropic, e daí em diante o `apt upgrade` também o atualiza. Versão mais nova que a do catálogo é mantida; `--force` ou `--version` voltam para a do catálogo.
- **`claude-code`:** se atualiza sozinho, na mesma [pasta](#pasta-compartilhada-com-o-instalador-oficial) que o plugin usa, e pode passar da versão do catálogo ou de uma versão fixada. Para o plugin controlar a versão, use `DISABLE_AUTOUPDATER=1`. A cópia do pacote `apt` (`/usr/bin/claude`) é outra, e o plugin não mexe nela.
- **`jetbrains-toolbox`:** se atualiza sozinho, e o `list` continua mostrando a versão que o plugin instalou. Para o plugin controlar a versão, desligue a atualização automática nas configurações do app. No Linux, o app cria o atalho no menu na primeira vez que abre (rode `jetbrains-toolbox`). O `remove` não apaga esse atalho, nem as IDEs e os dados em `~/.local/share/JetBrains`.
- **`flameshot`:** no Linux, só amd64. Precisa do FUSE, que o Ubuntu Desktop já tem. Para capturar com uma tecla, associe `flameshot gui` a ela nas configurações do sistema.
- **Atalho no menu de `flameshot`, `podman-desktop` e `postman` (Linux):** o `install` o cria sem perguntar. Para não criar, use `--without-setup` e abra o app pelo terminal. O `update` não cria o atalho: para tê-lo depois, remova e instale de novo. O do `podman-desktop` tem ícone genérico.
- **`bruno`, `mockoon`, `podman-desktop`, `postman` e `vscode` (Linux):** instalados na sua pasta, podem não abrir no Ubuntu 24.04 ou mais novo, que restringe o sandbox que eles usam.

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
