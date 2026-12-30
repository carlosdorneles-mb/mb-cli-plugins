# vault

Guarda as variáveis de ambiente de cada projeto e as carrega quando você roda um comando com `mb run`. Cada conjunto de variáveis é um **vault**: por exemplo, um `dev` e um `local`. Um valor pode ser uma referência do 1Password. Funciona no Linux e no macOS.

## Primeiro uso

O plugin precisa de uma versão recente do `mb`: atualize-o antes de instalar. Depois, na pasta do seu projeto:

```sh
mb plugins install vault
mb vault new dev --type personal
mb vault set dev PORT 3000
mb vault set dev DATABASE_URL op://Dev/loja-db/url
mb run "npm start"
```

A referência `op://Dev/loja-db/url` é inventada: troque-a por uma sua, ou pule essa linha. Para usar uma referência, você precisa do [1Password CLI](#1password).

O último comando roda o `npm start` com as variáveis do vault.

Para conferir o que foi guardado:

```console
$ mb vault show dev
VARIABLE      VALUE                 FROM
DATABASE_URL  op://Dev/loja-db/url  personal
PORT          3000                  personal
```

## Comandos

| Comando | O que faz |
|---|---|
| `mb run "<comando>"` | Roda um comando seu com as variáveis de um vault |
| `mb vault new [vault]` | Cria um vault. Sem o nome ou sem `--type`, pergunta. `--from-file .env` importa um arquivo |
| `mb vault list` | Lista os vaults do projeto e os globais. Aceita `--json` |
| `mb vault show [vault]` | Mostra as variáveis e de que tipo de vault cada uma veio. Aceita `--json` |
| `mb vault names [vault]` | Mostra só os nomes das variáveis e de que tipo de vault cada uma veio, sem nenhum valor. Aceita `--json` |
| `mb vault set <vault> <variável> [valor]` | Grava uma variável. Sem o valor, pergunta sem mostrar o que você digita. `--stdin` lê o valor da entrada padrão |
| `mb vault unset <vault> <variável>` | Tira uma variável |
| `mb vault edit <vault>` | Abre o vault no seu editor |
| `mb vault encrypt <vault>` | Criptografa os segredos que estão em texto puro num vault pessoal ou global |
| `mb vault use <vault>` | Define o vault padrão do projeto. `mb vault use --clear` tira o padrão |
| `mb vault trust <vault>` | Aprova o conteúdo atual de um vault do time |
| `mb vault remove <vault>` | Apaga um vault, com confirmação (`--yes` pula) |

## Rodar um comando

```console
$ mb run 'echo "port $PORT"'
Using vault dev
port 3000
```

A linha `Using vault dev` diz qual vault foi usado. Ela não se mistura com a saída do comando, e `--quiet` a esconde.

- **Entre aspas**, o comando é uma linha de shell (`sh`): `mb run "npm run build && npm start"` roda os dois com as variáveis. Use aspas simples quando o comando tem `$`. Com aspas duplas, o seu terminal troca o `$PORT` antes de o `mb` começar.
- **Sem aspas**, o programa roda direto: `mb run npm start`. Em `mb run npm run build && npm start`, só o primeiro recebe as variáveis.
- Serve qualquer programa, também pelo caminho: `mb run python3 app.py`, `mb run ./manage.py migrate`.
- `--vault`, `--env-file` e `--env` são flags deste plugin e só existem no `mb run` com ele instalado. Com o comando entre aspas, vêm antes ou depois dele: `mb run "npm start" --vault local`. Sem aspas, ou com um comando de uma palavra só, vêm **antes**: `mb run --vault local npm start`.
- Uma variável do vault vence a de mesmo nome que já está no seu terminal.

### Nomes publicados e `--`

O `mb run` também roda nomes publicados por plugins, e o `mb run list` mostra quais são. O vault nunca é carregado para eles. O que não é um nome publicado roda como comando, com as variáveis do vault. Isso vale também para um **nome digitado errado**: confira o que digitou.

Para rodar um comando seu que tem o mesmo nome de um publicado, ou que tem `:` na primeira palavra, ponha `--` antes:

```sh
mb run -- deploy
mb run -- rails:server
```

Uma flag do vault antes do comando (`--vault`, `--env-file` ou `--env`) tem o mesmo efeito do `--`.

## Os três tipos de vault

| Tipo | Para quem | Onde vale | Vai para o git |
|---|---|---|---|
| `personal` | Só você | Neste projeto | Não |
| `team` | Todos do projeto | Neste projeto | Sim, em `.mb/vaults/<vault>.yaml` |
| `global` | Só você | Em todos os seus projetos | Não |

O projeto é o repositório git. As worktrees de um repositório compartilham os vaults pessoais. Outro clone é outro projeto. Fora do git, o projeto é a pasta atual, ou a pasta acima dela que tenha `.mb/`.

Um vault do time só chega aos outros depois do seu commit e push.

O nome de um vault tem só letras minúsculas, números e hífens, e o arquivo termina em `.yaml`. O plugin não usa um arquivo de `.mb/vaults/` com outro nome, como `dev.yml`, `Dev.yaml` ou `my_vault.yaml`. O `mb vault list` e o `mb run` avisam quais são.

### Mesmo nome em mais de um tipo

Vaults de mesmo nome se somam, variável por variável, nesta ordem: `global`, `team`, `personal`. O último vence. Assim você troca só uma variável do `dev` do time, sem mexer no arquivo de todos:

```console
$ mb vault new dev --type team
$ mb vault set dev PORT 8080 --type team
$ mb vault set dev REGION sul --type team
$ mb vault show dev
VARIABLE      VALUE                 FROM
DATABASE_URL  op://Dev/loja-db/url  personal
PORT          3000                  personal
REGION        sul                   team
```

Quando o nome tem mais de um tipo, o `set`, o `unset`, o `edit` e o `remove` perguntam qual mudar. `--type` responde.

## Qual vault é carregado

Vale a primeira regra que se aplica. Se o vault dela não existe, é erro:

1. O de `--vault <nome>`.
2. O padrão do projeto, que você define com `mb vault use <nome>`. O padrão é só seu.
3. O único vault que existe, se há só um nome.
4. O que você escolher na pergunta. A escolha não fica guardada.

Num projeto sem nenhum vault, o comando roda com as variáveis do seu terminal, e o plugin avisa com `No vault found, running without one`.

Sem terminal, como no CI, não há pergunta. Com mais de um vault e sem padrão, o comando não roda e o código é `2`: use `--vault`.

### No CI

No CI não há terminal para aprovar, então um vault do time não roda numa máquina nova. Crie um vault no próprio job e escolha-o com `--vault`:

```console
$ mb vault new ci --type personal --from-file .env.ci
$ mb run --vault ci 'echo "port $PORT"'
Using vault ci
port 4000
```

Só o `--env-file` não resolve num projeto que tem vault do time: ele soma variáveis ao vault, não o substitui.

## Variáveis para uma execução só

Nada disto fica guardado:

```sh
mb run --env-file .env.test "npm start"
mb run --env PORT=5000 DEBUG=true "npm start"
```

- As variáveis se somam às do vault. A ordem é vault, `--env-file`, `--env`, e o último vence.
- As duas flags podem se repetir. Depois de `--env`, as palavras seguintes no formato `NOME=valor` também são variáveis.
- Ponha entre aspas um valor com espaço: `--env "MSG=bom dia"`.
- Se o projeto não tem vault, só essas variáveis se somam às do seu terminal.
- **Não digite um segredo em `--env`.** Ele fica no histórico do terminal e na lista de processos da máquina. O plugin avisa, mas roda. Use uma referência `op://` ou `--env-file`.

### Formato do arquivo `.env`

Uma variável por linha, no formato `NOME=valor`. Valem linhas em branco, comentários com `#`, `export` antes do nome e aspas simples ou duplas. Um valor ocupa uma linha só. Para uma quebra de linha, use `\n` entre aspas duplas. `${OUTRA}` não é trocado pelo valor de outra variável.

## Importar um `.env`

```console
$ mb vault new teste --type personal --from-file .env.test
$ mb vault show teste
VARIABLE  VALUE  FROM
DEBUG     false  personal
PORT      4000   personal
```

Com um valor vazio (`--from-file ""`), o vault é criado vazio, sem erro. Num script, confira se a variável com o caminho existe.

## Editar no seu editor

`mb vault edit dev` abre o vault no programa da variável `EDITOR`, ou no `vi` se ela não existe. O arquivo tem este formato:

```yaml
description: Desenvolvimento local   # opcional
account: minha-empresa               # opcional: conta do 1Password das referências deste arquivo
env:
  PORT: "3000"
  DATABASE_URL: op://Dev/loja-db/url
```

- Ao fechar, o plugin confere o arquivo. Se há um erro, ele pergunta se você quer editar de novo. Se a resposta for não, as mudanças são descartadas.
- Se não dá para gravar, por exemplo porque o vault mudou enquanto o editor estava aberto, o seu texto não se perde. A mensagem termina com `your text is kept in` e o caminho dele. Copie o que precisar e apague a pasta: ela tem o vault inteiro, com os segredos que você digitou em texto puro.
- `EDITOR` é um programa e os argumentos dele. Com um operador de shell, como `&&` ou `|`, o `edit` recusa antes de abrir. Um editor com janela precisa esperar você fechar o arquivo: `EDITOR="code --wait"`.
- Um segredo criptografado aparece como `enc:v1:...`. Deixe-o como está, ou troque-o pelo novo segredo, que é criptografado ao salvar. Copiado para outra variável, ele não abre, e o plugin recusa.
- Sem terminal, o `edit` não roda. Use o `mb vault set`.
- Depois de um `set` ou `unset`, os comentários e a ordem do arquivo ficam, mas as linhas em branco somem e o recuo pode mudar.

## 1Password

O jeito recomendado de guardar um segredo é uma referência `op://<cofre>/<item>/<campo>`. O vault guarda só o endereço. O valor é lido a cada `mb run` e não é gravado no disco.

```sh
mb vault set dev DATABASE_URL op://Dev/loja-db/url
```

- **A referência é o valor inteiro.** No meio de um texto maior, como `user:op://Dev/loja-db/senha`, ela não é lida, e o comando recebe o texto como está.
- **Instale o 1Password CLI**, o programa `op`. Ele é separado do aplicativo do 1Password: ter o aplicativo não basta. Depois, ligue a integração com o CLI nas configurações do aplicativo.
- **Conta:** se você tem mais de uma, ponha `account` no arquivo do vault, com o `mb vault edit`. Sem `account`, vale a `OP_ACCOUNT` do seu terminal ou a conta padrão do `op`. Uma referência em `--env` ou `--env-file` não usa o `account` do vault.
- **Desbloqueio:** o 1Password pode pedir a sua liberação a cada `mb run`. Mesmo com `MB_NO_INTERACTIVE=1`, o aplicativo ainda pode mostrar a janela dele.
- **Espera:** enquanto o `op` não responde, o terminal mostra `Waiting for 1Password...`, e a linha some no fim. Se ela demora, veja se o 1Password está esperando a sua liberação. `--quiet` a esconde.
- Se uma referência não pode ser lida, o comando não roda.
- Sem nenhuma referência nas variáveis carregadas, o `op` não é chamado e não precisa estar instalado.
- O plugin não esconde o que o seu comando imprime. Se ele mostra o segredo, o segredo aparece.

## Segredos sem o 1Password

Um segredo digitado num vault `personal` ou `global` é **criptografado no arquivo**, no `set`, no `edit` e no `--from-file`. A chave fica no cofre do sistema: o Keychain no macOS, o GNOME Keyring ou outro Secret Service no Linux. O `mb run` abre o segredo e o entrega ao comando.

- **Só é criptografado o que o plugin reconhece como segredo**, pela regra de [O que o `show` não esconde](#o-que-o-show-não-esconde). Todo o resto fica em texto puro, legível no arquivo. Para guardar um segredo que ele não reconhece, dê à variável um nome com `TOKEN` ou `SECRET`, ou use uma referência `op://`.
- **Protege o arquivo, não a sessão.** Uma cópia ou um backup da pasta não revela o segredo. Outro programa do seu usuário, com a sessão aberta, ainda consegue ler a chave.
- **Os segredos só abrem com a chave desta máquina.** Se você trocar de computador ou recriar o cofre do sistema, precisa gravá-los de novo. Guarde o original em outro lugar.
- **Sem cofre do sistema**, como no CI ou por SSH, o plugin pergunta se pode gravar em texto puro. Sem terminal, ele recusa: use uma referência `op://`, ou `--env-file` no `mb run`.
- **Um segredo gravado por uma versão antiga** continua em texto puro e funcionando. `mb vault encrypt dev` o criptografa. As cópias antigas do arquivo, como um backup, continuam com ele: se isso importa, troque a credencial.
- **Não volte para a versão `0.1.0`** com segredos criptografados: ela entrega ao comando o texto `enc:v1:...` no lugar do segredo.

- O `set` recusa um segredo na linha de comando, porque ele ficaria no histórico. Deixe o valor de fora, e o plugin pergunta: `mb vault set dev API_TOKEN`. Num script, use `--stdin`.
- A pergunta aceita **uma linha só** e troca as quebras de linha por espaços. Para uma chave ou um certificado, use a entrada padrão: `mb vault set dev PRIVATE_KEY --stdin < chave.pem`.
- Num vault `team`, o segredo iria para o git. O plugin pede confirmação e, sem terminal, recusa. No `edit`, ele pergunta só pelos segredos novos ou alterados. Se você responder não, nada do que editou é gravado.

### O que o `show` não esconde

O `show` mostra `***` no lugar de um valor só nestes casos. Nos nomes, maiúsculas e minúsculas valem o mesmo:

- o nome da variável tem, em qualquer parte, `TOKEN`, `SECRET`, `PASSWORD`, `PASSWD`, `APIKEY` ou `CREDENTIAL`, como em `PGPASSWORD`;
- o nome tem uma destas palavras, separada por `_`: `PASS`, `PWD`, `KEY` ou `AUTH`, como em `STRIPE_KEY`. `PWD` sozinho não é escondido, porque é a pasta atual do terminal;
- o valor é uma URL com senha, ou com um parâmetro que tem um desses nomes, como `?password=`;
- o valor está criptografado (`enc:v1:...`);
- o valor é uma chave privada (`BEGIN PRIVATE KEY`) ou começa como um token do GitHub, do GitLab, do Slack, do Stripe ou da AWS.

**Todo o resto aparece**, como `SSHPASS` ou um token no lugar do usuário de uma URL (`https://<token>@host`). O contrário também acontece: `MAXTOKENS` é escondido sem ser segredo. Os avisos e as recusas acima usam a mesma regra. Uma referência `op://` aparece como você a digitou, nunca o segredo.

## Usar com um assistente de IA

Um assistente ligado ao `mb`, como o Claude, pode chamar dois comandos deste plugin: `mb vault list` e `mb vault names`. Ele fica sabendo quais vaults e variáveis existem, e **não recebe nenhum valor**, nem as referências `op://`. O que esses comandos mostram vai para o provedor do assistente.

- O `mb vault show` não é oferecido a ele, porque [não esconde todo segredo](#o-que-o-show-não-esconde).
- Os vaults são de um projeto. O assistente precisa rodar **na pasta do projeto**, como o Claude Code aberto nela. No Claude Desktop, ele não acha os vaults do seu projeto.

## Aprovar um vault do time

Um vault do time vem do repositório, escrito por outra pessoa. As variáveis dele podem executar código na sua máquina ou entregar um segredo seu a um comando. Por isso, o plugin mostra o conteúdo e pergunta antes de usá-lo pela primeira vez:

```console
$ mb run "npm start"
Team vault dev (<pasta do projeto>/.mb/vaults/dev.yaml)
Description: Loja
VARIABLE  VALUE
PORT      8080
API_KEY   ***
Warning: hidden values: API_KEY. Read them first in <pasta do projeto>/.mb/vaults/dev.yaml
```

Depois vem a pergunta `Approve team vault dev? Its variables can run code or hand your secrets to a command.`

- **Leia as variáveis antes de aprovar.** Se aparece `Warning: hidden values`, a pergunta não mostra tudo: abra o arquivo e leia os valores escondidos.
- Quando o arquivo muda para um conteúdo que você ainda não aprovou, a pergunta volta. Um conteúdo já aprovado antes não pergunta de novo.
- O que você mesmo grava com `mb vault` já fica aprovado, desde que o conteúdo anterior também estivesse.
- **Sem terminal**, um vault ainda não aprovado não roda, e o código é `126`. Aprove uma vez, num terminal, com `mb vault trust dev`.
- A aprovação também é recusada quando a saída de erro vai para um arquivo (`2> erros.txt`), porque você não veria as variáveis. Rode o `mb vault trust dev` sem isso.

## Apagar

`mb vault remove dev` apaga um vault.

**`mb plugins remove vault --purge` apaga todos os seus vaults pessoais e globais, de todos os projetos, sem perguntar.** Não há como desfazer. Sem `--purge`, eles ficam no disco e voltam se você instalar o plugin de novo. Os vaults do time ficam no repositório nos dois casos.

Desinstalar o `mb` com `--purge` (`install.sh --uninstall --purge`) também apaga todos os vaults pessoais e globais.

Nos dois casos, a chave dos segredos continua no cofre do sistema. Sem os vaults, ela não abre nada, e uma nova instalação a usa de novo. Para apagá-la: `mbkit store remove vault/key --secret`. **Com vaults ainda no disco, isso inutiliza todos os segredos criptografados.**

Se você mudar a pasta do repositório de lugar ou de nome, ele passa a ser outro projeto: os vaults pessoais, o padrão e as aprovações dele não aparecem mais. Eles não foram apagados, e voltam se a pasta voltar ao caminho antigo. Um `git init` numa pasta que já tinha vaults também muda o projeto.

## Códigos de saída do `mb run`

Quando o comando roda, o código é o dele. Quando não roda:

| Código | O que aconteceu |
|---|---|
| `1` | O 1Password não entregou um valor, um segredo criptografado não abriu, ou você respondeu não à aprovação |
| `2` | Uso incorreto, vault que não existe ou inválido, mais de um vault sem terminal, ou arquivo `.env` ausente ou inválido |
| `126` | Vault do time não aprovado, `op` ou `git` não instalado, o `git` não conseguiu achar o projeto, ou o programa existe mas não pode ser executado |
| `127` | Programa não encontrado |
| `130` | Você cancelou com <kbd>Esc</kbd> ou <kbd>Ctrl</kbd>+<kbd>C</kbd> |

O seu comando também pode sair com um desses códigos. Num script, eles não provam que o comando deixou de rodar.

Os comandos `mb vault` saem com `0`, com `1` em caso de erro e com `130` se você cancelar. O `mb` usa `2`, `126` e `127` quando nem chega a rodar o plugin.

## Erros

| Mensagem | O que fazer |
|---|---|
| `No vault found, running without one` ou `no vault found; create one with: mb vault new` | O projeto não tem vault. No `mb run`, o comando roda mesmo assim. Se você esperava um vault, confira se você está na pasta certa, ou crie um |
| `more than one vault; name one (...) or set a default with mb vault use <name>: dev, local` | Escolha com `--vault`, ou defina o padrão com `mb vault use` |
| `vault "dev" not found; see mb vault list, or create it with mb vault new` | Confira o nome com `mb vault list` |
| `default vault "dev" not found; change it with mb vault use <name> or remove it with mb vault use --clear` | O vault padrão foi apagado. Escolha outro com `mb vault use`, ou tire o padrão |
| `--vault needs a value` | A flag veio vazia, em geral por uma variável que não existe no seu terminal |
| `vault "dev" has more than one type: choose one with --type team\|personal` | Diga qual mudar com `--type` |
| `.../dev.yaml: unknown field "accountt" at line 1` | O arquivo do vault tem um erro nessa linha. Corrija com `mb vault edit` |
| `team vault "dev" is new or changed; review it in a terminal with mb vault trust dev: no terminal to ask in` | Rode `mb vault trust dev` num terminal, sem redirecionar a saída de erro |
| `the value of API_TOKEN looks like a secret, and the command line stays in the shell history: ...` | Rode de novo sem o valor, e o plugin pergunta. O que você já digitou ficou no histórico: se é um segredo de verdade, troque-o |
| `a team vault goes to git and this looks like a secret: API_TOKEN; ...` | Use uma referência `op://` ou um vault pessoal |
| `the secret in API_TOKEN was not saved: cannot ... the vault of the system: ...` | O cofre do sistema não existe ou está bloqueado. Desbloqueie-o, use uma referência `op://` ou rode num terminal, onde o plugin pergunta se pode gravar em texto puro |
| `cannot read API_TOKEN: cannot read the key from the vault of the system: ...` | O cofre do sistema está bloqueado ou não responde. Desbloqueie-o e rode de novo. O segredo não se perdeu |
| `cannot read API_TOKEN: ...; set it again with mb vault set ...` | A chave que criptografou o segredo não existe mais, ou o valor foi alterado. Grave o segredo de novo |
| `variable API_TOKEN: ...; type the secret itself` | Um `enc:v1:...` foi copiado de outra variável ou de outro vault. Digite o próprio segredo |
| `variable API_TOKEN: a team vault cannot have an encrypted value, ...` | Um valor criptografado só abre na máquina de quem o gravou. Use uma referência `op://` |
| `no terminal to open an editor in: change one variable at a time with mb vault set` | O `edit` precisa de um terminal. Use o `mb vault set` |
| `EDITOR takes a program and its arguments, without shell operators: ...` | A `EDITOR` tem um operador de shell, como `&&`, ou aspas que não fecham. Ponha o comando num script e use o caminho dele na `EDITOR` |
| `the editor failed, so nothing was saved: exit status 127` | O programa da `EDITOR` não existe. Confira o nome |
| `.../dev.yaml changed while the editor was open: your changes were not saved; your text is kept in ...` | Outro comando mudou o vault enquanto você editava. Rode o `mb vault edit` de novo e copie as suas mudanças do arquivo indicado. Depois apague a pasta dele |
| `Ignored files in .mb/vaults: a vault is <name>.yaml, ...` | Renomeie os arquivos listados, por exemplo de `dev.yml` para `dev.yaml` |
| `invalid variable name: use letters, digits and underscores, and type the value as another word` | No `set`, separe com espaço: `mb vault set dev PORT 3000`, e não `PORT=3000` |
| `variable MB_X: names starting with MB_ are reserved` | Os nomes que começam com `MB_` são do `mb`. Use outro |
| `.env.test: line 1: not in the form NAME=value` | Corrija essa linha do arquivo. A mensagem não mostra o conteúdo, que pode ser um segredo |
| `cannot run nmp: command not found` ou `nmp: not found` | O programa não existe, ou o nome publicado está digitado errado |
| `cannot run the word after the variables of --env (...): command not found` | Faltam aspas num valor com espaço, ou uma flag do `mb run` veio depois das variáveis |
| `git is needed to find the project of ...: install it or add it to PATH` | A pasta é um repositório git, e o `git` não está no `PATH`. Instale-o |
| `no such file: bin/deploy; to run a script from a repository, use mbx bin/deploy` | O arquivo não existe a partir da pasta atual. Confira o caminho |
| `1Password CLI (op) is not installed: install it and run the command again` | Instale o 1Password CLI. O aplicativo não basta |
| `cannot read DATABASE_URL from 1Password: op failed: exit status 1` | A linha acima desta é do `op` e diz a causa. Confira a referência, a conta e se o 1Password está desbloqueado |
| `... This terminal keeps op away from the 1Password app (NoNewPrivs): run the command in a terminal outside VS Code` | No Linux, o terminal do VS Code pode impedir o `op` de falar com o aplicativo. Rode num terminal fora dele |

Em alguns Linux, como o Ubuntu, uma variável do seu terminal com um nome que o shell não aceita, como `a.b`, não chega ao comando. Nesse caso, rode o comando sem o `mb run`.
