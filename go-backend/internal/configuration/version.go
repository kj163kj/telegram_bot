package configuration

import (
    "context"
    "database/sql"
    "errors"

    "telegram-verify/go-backend/internal/database"
)

var ErrConflict=errors.New("configuration changed; reload before saving")

func Ensure(ctx context.Context,db *database.DB,resource string) error {
    _,err:=db.ExecContext(ctx,"INSERT IGNORE INTO configuration_versions (resource) VALUES (?)",resource)
    return err
}

// Lock the default scope first so inherited group writes share a consistent order.
func Write(ctx context.Context,db *database.DB,resource string,inherit bool,expected *int64,fn func(*sql.Tx) error) (int64,error) {
    var version int64
    err:=db.InTx(ctx,func(tx *sql.Tx) error {
        var defaults int64
        if inherit {
            if err:=tx.QueryRowContext(ctx,"SELECT version FROM configuration_versions WHERE resource='settings' FOR UPDATE").Scan(&defaults); err!=nil { return err }
        }
        if _,err:=tx.ExecContext(ctx,"INSERT IGNORE INTO configuration_versions (resource) VALUES (?)",resource); err!=nil { return err }
        var current int64
        if err:=tx.QueryRowContext(ctx,"SELECT version FROM configuration_versions WHERE resource=? FOR UPDATE",resource).Scan(&current); err!=nil { return err }
        if expected!=nil && *expected!=current+defaults { return ErrConflict }
        if err:=fn(tx); err!=nil { return err }
        _,err:=tx.ExecContext(ctx,"UPDATE configuration_versions SET version=version+1 WHERE resource=?",resource)
        version=current+defaults+1
        return err
    })
    return version,err
}

func Read(ctx context.Context,db *database.DB,resource string,inherit bool,fn func(*sql.Tx) error) (int64,error) {
    if err:=Ensure(ctx,db,resource); err!=nil { return 0,err }
    var version int64
    err:=db.InTx(ctx,func(tx *sql.Tx) error {
        query:="SELECT COALESCE(SUM(version),0) FROM configuration_versions WHERE resource=?"
        if inherit { query+=" OR resource='settings'" }
        if err:=tx.QueryRowContext(ctx,query,resource).Scan(&version); err!=nil { return err }
        return fn(tx)
    })
    return version,err
}
