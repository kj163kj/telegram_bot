package store

import (
    "context"
    "database/sql"
    "fmt"

    "telegram-verify/go-backend/internal/configuration"
)

func (s *Store) VersionedSettings(ctx context.Context,chatID *int64) (map[string]string,map[string]bool,int64,error) {
    resource:="settings"
    if chatID!=nil { resource=fmt.Sprintf("group:%d",*chatID); if err:=s.SeedGroupSettings(ctx,*chatID); err!=nil { return nil,nil,0,err } }
    values,overrides:=map[string]string{},map[string]bool{}
    version,err:=configuration.Read(ctx,s.db,resource,chatID!=nil,func(tx *sql.Tx) error {
        query:="SELECT `key`,value,1 FROM settings"
        var args []any
        if chatID!=nil { query="SELECT g.`key`,CASE WHEN g.is_override=1 THEN g.value ELSE COALESCE(s.value,g.value) END,g.is_override FROM group_settings g LEFT JOIN settings s ON s.`key`=g.`key` WHERE g.chat_id=?"; args=append(args,*chatID) }
        rows,err:=tx.QueryContext(ctx,query,args...)
        if err!=nil { return err }; defer rows.Close()
        for rows.Next() { var key,value string; var override bool; if err:=rows.Scan(&key,&value,&override); err!=nil { return err }; values[key]=value; overrides[key]=override }
        return rows.Err()
    })
    return values,overrides,version,err
}

func (s *Store) UpdateSettingsAtVersion(ctx context.Context,values map[string]string,expected *int64) (int64,error) {
    version,err:=configuration.Write(ctx,s.db,"settings",false,expected,func(tx *sql.Tx) error {
        for key,value:=range values { if _,err:=tx.ExecContext(ctx,"INSERT INTO settings (`key`,value) VALUES (?,?) ON DUPLICATE KEY UPDATE value=VALUES(value)",key,value); err!=nil { return err } }
        return nil
    })
    if err==nil { s.InvalidateAll() }
    return version,err
}

func (s *Store) UpdateGroupSettingsAtVersion(ctx context.Context,chatID int64,values map[string]string,inherit []string,expected *int64) (int64,error) {
    version,err:=configuration.Write(ctx,s.db,fmt.Sprintf("group:%d",chatID),true,expected,func(tx *sql.Tx) error {
        for key,value:=range values { if _,err:=tx.ExecContext(ctx,"INSERT INTO group_settings (chat_id,`key`,value,is_override) VALUES (?,?,?,1) ON DUPLICATE KEY UPDATE value=VALUES(value),is_override=1",chatID,key,value); err!=nil { return err } }
        for _,key:=range inherit { if _,err:=tx.ExecContext(ctx,"UPDATE group_settings SET is_override=0 WHERE chat_id=? AND `key`=?",chatID,key); err!=nil { return err } }
        return nil
    })
    if err==nil { s.InvalidateGroup(chatID) }
    return version,err
}
