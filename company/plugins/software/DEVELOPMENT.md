# Desenvolvimento do plugin `software`

Para quem mexe no código. O manual de quem usa é o [`README.md`](README.md), e a manutenção do catálogo está em [`catalog/README.md`](catalog/README.md).

## Comandos

    make test                 # go test ./...
    make catalog-check        # valida a pasta catalog/
    make catalog-hash URL=... # sha256 de um download
    make catalog-outdated     # compara o catálogo com as versões dos fabricantes
    make catalog-update       # troca a versão dos desatualizados no YAML (NAME=... para um só)
    make release              # catalog-check e os binários em bin/ (linux e darwin, amd64 e arm64)

O `make release`, que o CI roda antes de criar a tag, roda o `catalog-check` primeiro: um catálogo inválido nunca chega a uma tag.

Os comandos do manifest rodam `run/<comando>.sh`, que executa `bin/software-<os>-<arch>`. O comando oculto `binary` lista esses binários nas chaves `<os>/<arch>` do `run`: é isso que diz ao `mb` que eles são gerados pelo CI, então ficam fora da regra de subir a versão e o `mb plugins validate --release` exige os quatro na tag. Não apague esse comando. O `bin/` fica no `.gitignore` e nunca vai para a `main`.

- **Quem instala recebe o binário pronto.** A tag já traz os quatro binários, compilados pelo CI: a pessoa não compila nada nem precisa do Go. Só quem desenvolve compila, com `make link` ou `make build` na raiz, e apenas para a própria máquina.
- **O catálogo não vai dentro do binário.** Os YAMLs ficam em `catalog/`, ao lado dele, e são lidos a cada execução. Com a pasta vinculada (`make link`), a mudança num YAML vale no comando seguinte, sem recompilar; só mudança no código Go pede `make build`. Para quem instalou, o catálogo novo chega com a versão nova do plugin.

Teste de ponta a ponta sem tocar na sua pasta: aponte `HOME` (e `XDG_*`) para uma pasta temporária, rode `mb plugins marketplace link company` na raiz do repositório e use `mb software ...`.

## Arquivos do plugin na máquina

Além das pastas descritas em [Onde instala](README.md#onde-instala), o plugin grava na pasta de dados dele (`MB_PLUGIN_DATA`):

| Arquivo | O que guarda |
|---|---|
| `state.json` | O que foi instalado, a versão e se está fixada |
| `init.sh` e `shell/<software>.sh` | A carga dos softwares com `init`. A cada instalação, `shell/<software>.sh` passa a apontar para a versão nova |

## Versão do `mb`

- O alias `mb soft` exige um `mb` que aceite alias de plugin. Um mais antigo recusa o plugin com `unknown field "aliases"`.
- O `list --kind` sem valor pergunta o tipo. Um `mb` mais antigo, sem essa pergunta, responde com erro de uso (`2`).

## Segurança

- Todo download de `github` ou `url` exige `sha256`, e o arquivo é conferido antes de qualquer outra coisa tocar nele; divergência cancela a instalação. O `verify` é só uma conferência a mais: ele lê o que o arquivo diz de si mesmo (e o `verify: command` chega a executá-lo), então não prova quem o fez. `apt` e `brew` não levam `sha256` porque têm integridade própria e assinada (o índice do apt, o `sha256` das bottles do brew). `uv` também não leva: o pacote vem do PyPI, ou do índice que a pessoa definiu em `UV_DEFAULT_INDEX` ou `UV_INDEX_URL` (um mirror, por exemplo), e o `uv` confere os hashes que o índice publica, mas nada no catálogo fixa esses hashes nem as dependências do pacote. É uma confiança nesse índice, decidida para ferramentas Python sem binário próprio.
- Escopo `system` (`.deb` ou `.pkg` instalado para todos, com `sudo`) segue a mesma regra. Sem `scope` no catálogo, vale `user`.
- Só `https`, inclusive nos redirecionamentos.
- O download vai para uma pasta privada em `/tmp/mb-software-*` (modo `0700`) e ela é apagada ao fim: com sucesso, erro, Ctrl+C ou terminal fechado (`SIGINT`, `SIGTERM`, `SIGHUP`, `SIGQUIT`).
- Instalar é tudo ou nada: falha deixa a versão anterior como estava.
- O `.deb` de escopo `user` é extraído na pasta da pessoa (`dpkg-deb -x`), sem `dpkg -i` e sem `sudo`. O `bin` do catálogo precisa apontar para o arquivo real: link absoluto do pacote é recusado.
- `setup` pode rodar qualquer programa da máquina, com as permissões da pessoa. A pergunta diz o que ele faz e mostra o comando, se couber numa linha; o texto inteiro fica no `mb software info`. Com `--yes`, sem terminal ou com `ask: false` no catálogo, ele roda sem pergunta. A proteção é a revisão do catálogo no PR e o `mb`, que recusa rodar um plugin instalado com arquivo alterado (não vale para uma pasta vinculada com `make link`). Veja [Declarar configuração](catalog/FORMAT.md#declarar-configuração).
- `verify` roda um comando fixo do plugin (a versão do binário, `dpkg-deb -f`, `brew list`, `defaults read`). O catálogo só escolhe o tipo e os argumentos do `--version`.
- Versão com `revoked: true` não instala e é trocada no próximo `update`.

### Confirmação

- Só o `remove` é `destructive` no manifest, então só ele passa pela confirmação do `mb` (`--yes` pula). O que é escolhido na lista passa por uma segunda, com os nomes (veja [Escolher vários](README.md#escolher-vários)).
- O `update --force` não pede confirmação, e isso é um desvio deliberado da especificação, que pedia confirmação também para `--force`. O `destructive` do `mb` vale por comando, não por flag, e a decisão foi não criar um comando à parte. O `--force` reinstala a versão recomendada (aprovada) de cada software e tira a fixação de quem estava fixado; não apaga dado da pessoa.
