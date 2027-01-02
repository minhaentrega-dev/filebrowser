package vault

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportFromLocalProvider(t *testing.T) {
	mgr, dir := setupManager(t)
	if err := mgr.Unlock("certa"); err != nil {
		t.Fatal(err)
	}
	defer mgr.Lock()

	src := filepath.Join(dir, "origem")
	os.MkdirAll(filepath.Join(src, "fotos"), 0700)
	os.WriteFile(filepath.Join(src, "fotos", "a.jpg"), []byte("foto-a"), 0600)
	os.WriteFile(filepath.Join(src, "fotos", "b.jpg"), []byte("foto-b"), 0600)
	os.WriteFile(filepath.Join(src, "doc.txt"), []byte("documento"), 0600)

	// Origem local SEM crypt (leitura); destino é o cofre (cifrado).
	p, err := mgr.AddProvider("Origem", "local", false, map[string]string{"path": src})
	if err != nil {
		t.Fatalf("add origem: %v", err)
	}

	entries, err := mgr.Browse(p.ID, "")
	if err != nil {
		t.Fatalf("browse: %v", err)
	}
	if len(entries) != 2 || !entries[0].IsDir || entries[0].Name != "fotos" {
		t.Fatalf("browse inesperado: %+v", entries)
	}
	est, err := mgr.Estimate(p.ID, []string{"fotos", "doc.txt"})
	if err != nil || !est.Known || est.Files != 3 {
		t.Fatalf("estimate: %+v %v", est, err)
	}

	var items []error
	err = mgr.RunImport(context.Background(), "job1", ImportSpec{
		ProviderID: p.ID, Paths: []string{"fotos", "doc.txt"}, Dest: "/Importados",
	}, nil, func(idx int, err error, deleted bool) { items = append(items, err) })
	if err != nil {
		t.Fatalf("import: %v (itens %v)", err, items)
	}
	raw := filepath.Join(dir, "vault-raw", "Importados")
	if b, _ := os.ReadFile(filepath.Join(raw, "fotos", "a.jpg")); string(b) != "foto-a" {
		t.Fatalf("foto não importada: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(raw, "doc.txt")); string(b) != "documento" {
		t.Fatalf("doc não importado: %q", b)
	}

	// Pular existentes: muda a origem, reimporta sem sobrescrever.
	os.WriteFile(filepath.Join(src, "doc.txt"), []byte("NOVO"), 0600)
	if err := mgr.RunImport(context.Background(), "job2", ImportSpec{
		ProviderID: p.ID, Paths: []string{"doc.txt"}, Dest: "/Importados",
	}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(raw, "doc.txt")); string(b) != "documento" {
		t.Fatalf("pular existentes falhou: %q", b)
	}
	// Sobrescrever: atualiza.
	if err := mgr.RunImport(context.Background(), "job3", ImportSpec{
		ProviderID: p.ID, Paths: []string{"doc.txt"}, Dest: "/Importados", Overwrite: true,
	}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(raw, "doc.txt")); string(b) != "NOVO" {
		t.Fatalf("sobrescrever falhou: %q", b)
	}

	// Destino em provedor sem crypt: BLOQUEADO (criptografia obrigatória).
	if err := mgr.ValidateImportDest("/" + p.Slug); !errors.Is(err, ErrDestNotEncrypted) {
		t.Fatalf("destino sem crypt devia bloquear: %v", err)
	}
	err = mgr.RunImport(context.Background(), "job4", ImportSpec{
		ProviderID: p.ID, Paths: []string{"doc.txt"}, Dest: "/" + p.Slug,
	}, nil, nil)
	if !errors.Is(err, ErrDestNotEncrypted) {
		t.Fatalf("import pra destino sem crypt devia bloquear: %v", err)
	}
}

func TestImportLockedAndOAuthProvider(t *testing.T) {
	mgr, dir := setupManager(t)
	// Trancado: browse/import recusam.
	if _, err := mgr.Browse("principal", ""); !errors.Is(err, ErrLocked) {
		t.Fatalf("browse trancado: %v", err)
	}
	if err := mgr.Unlock("certa"); err != nil {
		t.Fatal(err)
	}
	defer mgr.Lock()

	token := `{"access_token":"segredo-token","refresh_token":"segredo-refresh","expiry":"2027-01-01T00:00:00Z"}`
	p, err := mgr.AddProvider("Meu Drive", "drive", false, map[string]string{
		"clientId": "cid", "clientSecret": "segredo-secret", "token": token,
	})
	if err != nil {
		t.Fatalf("add drive: %v", err)
	}
	if p.PublicFields()["token"] != "" || p.PublicFields()["clientSecret"] != "" {
		t.Fatal("token/secret não podem voltar pra UI")
	}
	stateBytes, _ := os.ReadFile(filepath.Join(dir, "state.json"))
	if strings.Contains(string(stateBytes), "segredo-token") ||
		strings.Contains(string(stateBytes), "segredo-secret") {
		t.Fatal("credencial OAuth vazou em claro no estado")
	}
	cfg, _ := os.ReadFile(filepath.Join(dir, "run", "rclone.conf"))
	if !strings.Contains(string(cfg), "type = drive") {
		t.Fatal("config devia ter remote drive")
	}

	// iCloud experimental: config iclouddrive, senha obscured (não em claro).
	ic, err := mgr.AddProvider("iCloud", "icloud", false, map[string]string{
		"appleId": "eu@icloud.com", "password": "senha-app-icloud",
	})
	if err != nil {
		t.Fatalf("add icloud: %v", err)
	}
	_ = ic
	cfg, _ = os.ReadFile(filepath.Join(dir, "run", "rclone.conf"))
	if !strings.Contains(string(cfg), "type = iclouddrive") ||
		strings.Contains(string(cfg), "senha-app-icloud") {
		t.Fatal("config iCloud errada ou senha em claro")
	}
	stateBytes, _ = os.ReadFile(filepath.Join(dir, "state.json"))
	if strings.Contains(string(stateBytes), "senha-app-icloud") {
		t.Fatal("senha iCloud vazou em claro no estado")
	}
}

func TestParseStatsLine(t *testing.T) {
	prog := &ImportProgress{}
	line := "Transferred:   	  1.500 MiB / 3.000 MiB, 50%, 1.000 MiB/s, ETA 2s"
	if !parseStatsLine(line, prog, 0, 0, 0) {
		t.Fatal("linha de bytes não parseada")
	}
	if prog.BytesDone != 1572864 || prog.SpeedBps != 1048576 || prog.EtaSeconds != 2 {
		t.Fatalf("progresso errado: %+v", prog)
	}
	if !parseStatsLine("Transferred:            3 / 10, 30%", prog, 0, 0, 0) || prog.FilesDone != 3 {
		t.Fatalf("arquivos errado: %+v", prog)
	}
	if !parseStatsLine("Checks:                 5 / 10, 50%", prog, 0, 0, 0) || prog.FilesSkipped != 2 {
		t.Fatalf("pulados errado: %+v", prog)
	}
}

func TestImportMoveDeletesSourceAfterVerify(t *testing.T) {
	mgr, dir := setupManager(t)
	if err := mgr.Unlock("certa"); err != nil {
		t.Fatal(err)
	}
	defer mgr.Lock()
	src := filepath.Join(dir, "origem-move")
	os.MkdirAll(filepath.Join(src, "fotos"), 0700)
	os.WriteFile(filepath.Join(src, "fotos", "a.jpg"), []byte("foto-a"), 0600)
	os.WriteFile(filepath.Join(src, "doc.txt"), []byte("documento"), 0600)
	p, err := mgr.AddProviderTemporary("Origem Move", "local", false, map[string]string{"path": src}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Temporary {
		t.Fatal("provedor devia ser temporário")
	}
	var deleted []bool
	var prog ImportProgress
	err = mgr.RunImport(context.Background(), "job-move", ImportSpec{
		ProviderID: p.ID, Paths: []string{"fotos", "doc.txt"}, Dest: "/Movidos", Move: true,
	}, func(pr ImportProgress) { prog = pr },
		func(idx int, err error, del bool) { deleted = append(deleted, del) })
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	if len(deleted) != 2 || !deleted[0] || !deleted[1] {
		t.Fatalf("itens deviam estar deletados: %v", deleted)
	}
	if prog.FilesDeleted != 2 {
		t.Fatalf("FilesDeleted=%d, esperado 2", prog.FilesDeleted)
	}
	if _, err := os.Stat(filepath.Join(src, "fotos")); !os.IsNotExist(err) {
		t.Fatal("pasta origem devia ter sido apagada")
	}
	if _, err := os.Stat(filepath.Join(src, "doc.txt")); !os.IsNotExist(err) {
		t.Fatal("doc origem devia ter sido apagado")
	}
	raw := filepath.Join(dir, "vault-raw", "Movidos")
	if b, _ := os.ReadFile(filepath.Join(raw, "fotos", "a.jpg")); string(b) != "foto-a" {
		t.Fatalf("foto movida não está no destino: %q", b)
	}
	// Principal como origem: bloqueado.
	if _, err := mgr.Browse("principal", ""); !errors.Is(err, ErrPrimarySource) {
		t.Fatalf("principal como origem devia bloquear: %v", err)
	}
}
