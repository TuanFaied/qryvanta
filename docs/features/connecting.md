# Connecting to SQL Server

Qryvanta connects to Microsoft SQL Server 2016 and later, and to Azure SQL Database.

## Adding a connection

Choose **New connection** in the explorer (or the connection menu in the header), fill in the
dialog, and choose **Test connection** before **Save**.

| Field | What to enter |
|---|---|
| **Name** | Any name you like; it must be unique. |
| **Server** | A host name or IP address, `host\instance` for a named instance, or `localhost`. Local SQL Server Express works over shared memory or named pipes, so TCP need not be enabled. |
| **Port** | Only when the server does not listen on 1433, or you do not use the SQL Server Browser for a named instance. |
| **Database** | The database to start in. Leave it empty for the login's default database. |
| **Method** | **SQL Server authentication** (a login and password) or **Windows authentication** (you, as the Windows user running Qryvanta; no password is stored). |
| **Encryption** | **Mandatory** (the default), **Strict** (TDS 8, for servers that require it) or **Optional**. Encryption cannot be turned off: the login packet carries the password. |
| **Trust server certificate** | Only for a development server with a self-signed certificate. For production, install a certificate the computer trusts instead. |
| **Read-only application intent** | Routes the connection to a readable secondary in an availability group. It does not stop writes by itself. |
| **Connection timeout** | Seconds to wait for the server; empty uses the setting (15 seconds by default). |

**Test connection** connects, reports the server's version and edition, how long it took, and what
the login could change (below), and disconnects again. A failure explains what to check: the
server name and port, the firewall, the login, or the certificate.

## Where passwords are kept

- Passwords are stored in **Windows Credential Manager**, never in a file, and never sent to the
  app's window: the dialog shows only that a password is saved.
- To change a password, type the new one; to remove it, tick **Remove saved password**.
- **A saved password is bound to where it was saved for.** If you change the server, port, login
  or encryption of a saved connection (or turn on *Trust server certificate*), Qryvanta asks for
  the password again instead of sending the saved one to the new settings.
- Deleting a connection deletes its saved password.

## Use a read-only login

Read-only mode (on by default) checks every script and runs it in a transaction that is rolled
back, but **a login that cannot write is the only reliable guarantee**. See
[Read-only mode](read-only-mode.md). For debugging, ask your DBA for a login with `db_datareader`
(and `VIEW DEFINITION`, so the explorer and the metadata rules can see the tables):

```sql
CREATE LOGIN qryvanta_debug WITH PASSWORD = '<a strong password>';
-- In each database you debug:
CREATE USER qryvanta_debug FOR LOGIN qryvanta_debug;
ALTER ROLE db_datareader ADD MEMBER qryvanta_debug;
GRANT VIEW DEFINITION TO qryvanta_debug;
```

Qryvanta shows what the current login could change in the current database, in the status bar
and in the connection test:

| Shown | Meaning |
|---|---|
| **Read-only login** | No permission was found that lets the login change data or schema. |
| **May modify via procedures** | No direct write permission, but the login can run procedures that may change data on its behalf. |
| **Login can modify data** | The login has direct permission to change data or schema (for example `db_datawriter`, `db_owner` or `sysadmin`). The reasons are listed. |
| **Unknown** | The check could not be completed; the connection still works. |

This is guidance, not a guarantee: permissions can change, and some paths (ownership chaining,
signed modules, linked servers) are not visible to the login. It is checked again whenever the
current database changes.

## The explorer

Once connected, the explorer lists the server's databases and, in each, its tables, views,
procedures and functions, with columns, types and keys. It shows only what the login can see.
The database you pick in the header's database selector is the one queries run in; each editor
tab remembers its own connection and database.

- **Refresh** reloads the lists and checks the login's permissions again.
- **Disconnect** closes the connection. Stop running queries first.
- A node that cannot be loaded says why (not connected, no permission, timed out, connection
  lost) and offers to retry.

## When the connection drops

If the server restarts or the network fails, a running query ends with "The connection to the
server was lost. Run the query again to reconnect." The next query reconnects by itself, and
connections that died while idle are replaced before they are used. If the server stops
answering without closing the connection, the query stops at its timeout instead. See
[Writing and running queries](running-queries.md#limits).
