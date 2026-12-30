# AGENTS.md

Guia para agentes de IA que mexem no plugin `vault`. As regras do repositório estão no [`AGENTS.md` da raiz](../../../AGENTS.md) e valem aqui também. Este arquivo traz só o que é próprio do plugin.

O comportamento para quem usa está no [`README.md`](README.md). As decisões do código, a compilação e o que não foi testado estão no [`DEVELOPMENT.md`](DEVELOPMENT.md). Mudou uma mensagem, um código de saída ou a precedência, atualize o README. Mudou uma decisão, atualize o DEVELOPMENT.

## Onde fica cada coisa

```
main.go               monta o ambiente, despacha o comando e decide o código de saída
internal/commands/    os comandos como funções sobre um Env, a escolha do vault e o autocompletar
internal/executor/    o `exec`: junta vault, `--env-file` e `--env`, monta o ambiente e roda o comando
internal/onepassword/ leitura das referências `op://` pelo `op`; `testdata/fake-op.sh` é o `op` falso dos testes
internal/mbkit/       perguntas e log pelo binário mbkit, e o estado do terminal
internal/dotenv/      leitura do formato .env
internal/vault/       formato do arquivo: ler, gravar e tirar variável, nomes válidos e o que é segredo
internal/seal/        criptografia dos segredos e a chave deles, que fica no cofre do sistema
internal/project/     o projeto de uma pasta e o id dele
internal/store/       onde fica cada tipo de vault, o padrão do projeto e a soma por precedência
internal/trust/       hashes dos conteúdos aprovados de vault do time
internal/atomicfile/  gravação atômica, pasta 0700 e trava entre processos, comum ao store e ao trust
```

## Antes de dar a tarefa como pronta

`gofmt -l . && go vet ./... && GOOS=darwin go vet ./... && go test -race ./...` na pasta do plugin, e `make validate` na raiz.

## Regras

- **Nenhum valor de variável vai para log, mensagem de erro ou argumento de processo.** Nunca repasse um erro da biblioteca de YAML ou de JSON: ele cita trechos do texto.
- **`mb vault show` nunca recebe `mcp: true`.** A máscara dele adivinha o que é segredo. Para clientes de IA existe o `names`, que só imprime os nomes.
- **Não repita no erro um nome inválido** que a pessoa digitou: pode ser um valor fora do lugar.
- **O comando só roda com todas as variáveis.** Qualquer falha antes dele termina sem rodá-lo.
- **Códigos:** `mb vault ...` sai com `0`, `1` ou `130`. Só o `exec` usa `2`, `126` e `127`, por `executor.ExitError`.
- **Texto que veio de arquivo** passa por `OneLine` antes de ir para a tela e, na aprovação, por `escaped`.
- **Uma mensagem tem no máximo uma `--flag` seguida de texto:** o `mbkit` lê `--x--` como estilo e tira os hífens.
- **Quem lê um vault, muda e grava faz tudo dentro de `locked`,** e nunca com uma pergunta ou o editor aberto. Pergunte antes e, com a trava, leia de novo.
- **O texto que a pessoa editou não se perde:** se não foi gravado, o `edit` guarda a cópia e o erro diz onde (`KeptError`). Só um não a uma pergunta o descarta.
- **Nada espera por uma resposta sem terminal.** Toda pergunta trata `mbkit.ErrNoTerminal` com um erro que diz a flag ou o comando que a substitui.
- **Todo valor que a pessoa grava passa por `protect`,** antes de ir para o arquivo. Um segredo nunca vai em texto puro para um vault pessoal ou global sem um sim.
- **Nunca crie outra chave por cima de uma que existe, nem quando o cofre do sistema falha:** só com a certeza de que ela não está lá, e com um sim se já houve uma. Sem ela, todos os segredos se perdem.
- **O formato `enc:v1:` está nos arquivos das pessoas.** Mudou o algoritmo ou o que é autenticado, vira `enc:v2:`, e o `v1` continua abrindo.
- **`__refs` é interno:** não o ponha no manifest, na ajuda nem no README.
- **Teste nunca chama o `op` real**, nem o cofre do sistema, nem usa o `HOME` da pessoa. O `PATH` de cada teste tem só uma pasta com os programas de que ele precisa.
