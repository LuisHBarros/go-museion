# Três bancos, um só SQL

SQLite, PostgreSQL e MySQL rodam as mesmas consultas. Aqui estão as poucas regras que fazem isso funcionar, e aquela que o SQLite não consegue ensinar.

## Escreva ? e passe pelo Dialect

`db.Dialect`, em `internal/platform/db/dialect.go`, é o nome do banco de dados em uso. Escreva cada consulta como uma constante com marcadores `?` e execute-a por meio do dialeto:

```go
err := r.d.QueryRow(ctx, r.db,
	`SELECT COUNT(*) FROM bookmarks WHERE user_id = ? AND book_id = ?`,
	userID, bookID).Scan(&n)
```

No PostgreSQL, `Rebind` transforma os marcadores em `$1` e `$2`. Use `InsertID` para obter um id novo e `Upsert` para inserir ou atualizar, porque os três fazem isso de formas diferentes. Uma regra de lint, `constantSQL`, recusa uma consulta montada em pedaços.

## Transações

`db.WithTransaction` faz commit quando sua função devolve nil e rollback em caso de erro ou panic. Sua função recebe um `tx`. Use-o em todas as consultas lá dentro.

Recorrer ao pool em vez dele é pior no SQLite. O pool tem uma conexão só, a transação está com ela, e a sua consulta fica esperando.

## Trave primeiro

Um limite como “1.000 marcadores em um livro” é uma contagem seguida de uma inserção. Duas requisições podem contar 999 ao mesmo tempo. Esta é a resposta, em `reading/bookmark_repository.go`:

```go
func (r *Repository) CountBookmarksForUpdate(ctx context.Context, userID, bookID int64) (int64, error) {
	if err := r.d.LockRow(ctx, r.db, `SELECT id FROM users WHERE id = ?`, userID); err != nil {
		return 0, err
	}
	return r.CountBookmarks(ctx, userID, bookID)
}
```

`LockRow` acrescenta `FOR UPDATE`, então uma segunda requisição do mesmo usuário espera até a primeira fazer commit. Ela precisa ser a **primeira** instrução da transação. O MySQL fixa o que uma transação enxerga no primeiro `SELECT` simples dela, então uma trava obtida depois protege uma contagem antiga.

## Confira na própria escrita

A outra saída é colocar a condição na instrução que escreve. O gerador de capas só salva a tarefa se nada mudou desde que ele a leu:

```go
"UPDATE cover_jobs SET attempts = ?, next_attempt_at = ?, last_error = ? WHERE attempts = ? AND " + ofBook
```

`ofBook` também confere o `uid` do livro, porque o SQLite pode dar um id apagado ao próximo livro.

## Horários

Use `db.Now()`, nunca `time.Now().UTC()`. Ela corta o horário em microssegundos, que é o que os três guardam. Caso contrário, o horário que você devolve depois de salvar difere do que você lê mais tarde.

## Migrações

Uma mudança de esquema é um arquivo up e um arquivo down com o mesmo número, três vezes:

```text
migrations/sqlite/0020_thing.up.sql
migrations/sqlite/0020_thing.down.sql
migrations/postgres/...
migrations/mysql/...
```

Pegue o próximo número livre. Os arquivos são embutidos no binário. O servidor nunca migra sozinho, então rode `make migrate-up` ou ele se recusa a iniciar.

## Por que o SQLite esconde condições de corrida

O SQLite recebe uma conexão só, então as transações dele nunca se sobrepõem. Ali, `LockRow` não faz nada. Um código sem trava nenhuma passa em todos os testes no SQLite e falha nos outros dois.

Por isso, o teste de um limite usa `dbtest.Race`, que dispara muitas requisições de uma vez, e você precisa rodá-lo também em um servidor. `TestBookmarkLimitRace`, em `reading`, é um bom exemplo para copiar. [Testes](tests.md) mostra como.
