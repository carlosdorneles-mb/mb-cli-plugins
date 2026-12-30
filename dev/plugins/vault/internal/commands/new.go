package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"

	"vault/internal/dotenv"
	"vault/internal/mbkit"
	"vault/internal/store"
	"vault/internal/vault"
)

// In the order of allTypes.
var typeLabels = []string{"Only me, in this project", "Everyone on this project (goes to git)", "Only me, in all my projects"}

// New creates a vault, empty or with the variables of an env file.
func New(ctx context.Context, e Env, args []string) error {
	if len(args) > 1 {
		return errors.New("usage: mb vault new [vault]; see mb vault new --help")
	}
	t, err := typeFlag(e)
	if err != nil {
		return err
	}
	name := ""
	if len(args) == 1 {
		name = args[0]
	} else {
		name, err = e.Input(ctx, "Name of the vault", vault.NamePattern)
		if errors.Is(err, mbkit.ErrNoTerminal) {
			return errors.New("name the vault: mb vault new <name> --type personal|team|global")
		}
		if err != nil {
			return err
		}
	}
	if !vault.ValidName(name) {
		return vault.ErrName
	}
	if t == "" {
		label, err := e.Select(ctx, "Who is the vault for?", typeLabels)
		if errors.Is(err, mbkit.ErrNoTerminal) {
			return errors.New("say who the vault is for: --type personal|team|global")
		}
		if err != nil {
			return err
		}
		i := slices.Index(typeLabels, label)
		if i < 0 {
			return errors.New("unexpected answer to who the vault is for")
		}
		t = allTypes[i]
	}
	if err := checkAbsent(e, t, name); err != nil {
		return err
	}

	content := []byte("env: {}\n")
	if path := e.Getenv("MB_FLAG_FROM_FILE"); path != "" {
		if content, err = importFile(ctx, e, t, name, path, content); err != nil {
			return err
		}
	}
	err = locked(ctx, e, t, func() error {
		// Again: another command may have created it since.
		if err := checkAbsent(e, t, name); err != nil {
			return err
		}
		return save(ctx, e, t, name, nil, content)
	})
	if err != nil {
		return err
	}
	e.Log("success", "Created vault "+name, "type", string(t), "file", OneLine(e.Store.Path(t, name)))
	return nil
}

func checkAbsent(e Env, t store.Type, name string) error {
	_, err := e.Store.Read(t, name)
	if err == nil {
		return fmt.Errorf("%s vault %q already exists; change it with mb vault set or mb vault edit", t, name)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// ReadEnvFile returns the variables of an env file. An error has the path and
// nothing of the content.
func ReadEnvFile(ctx context.Context, path string) ([]vault.Var, error) {
	data, err := readInput(ctx, func() (io.ReadCloser, error) { return os.Open(path) })
	var bad *fs.PathError // it already names the file
	if errors.As(err, &bad) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	vars, err := dotenv.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return vars, nil
}

// importFile adds every variable of the env file to content, or none.
func importFile(ctx context.Context, e Env, t store.Type, name, path string, content []byte) ([]byte, error) {
	vars, err := ReadEnvFile(ctx, path)
	if err != nil {
		return nil, err
	}
	if vars, err = protect(ctx, e, t, name, vars); err != nil {
		return nil, err
	}
	for _, v := range vars {
		if content, err = vault.SetVar(content, v.Name, v.Value); err != nil {
			return nil, err
		}
	}
	return content, nil
}
