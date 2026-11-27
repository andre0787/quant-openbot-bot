"""Reference PAPER consumer using a durable, local simulated transport."""
import argparse
from contextlib import closing
import json
import sqlite3
import subprocess

def cli(binary, state, action, *args):
    return subprocess.check_output([binary, "papertrade", action, "--state", state, *args], text=True)

def consume(notifications, deliver, confirm):
    for notification in notifications:
        event_id = notification["id"]
        if not event_id:
            raise ValueError("notificação sem ID")
        deliver(notification)
        confirm(event_id)

def deliver_local(receipts, book, notification):
    payload = json.dumps(notification, sort_keys=True, separators=(",", ":"))
    with closing(sqlite3.connect(receipts, timeout=10)) as db, db:
        db.execute("""
            CREATE TABLE IF NOT EXISTS deliveries(
                book TEXT NOT NULL, event_id TEXT NOT NULL, payload TEXT NOT NULL,
                PRIMARY KEY(book, event_id)
            )
        """)
        key = (book, notification["id"])
        db.execute("INSERT OR IGNORE INTO deliveries VALUES (?, ?, ?)", (*key, payload))
        stored, = db.execute("SELECT payload FROM deliveries WHERE book=? AND event_id=?", key).fetchone()
        if stored != payload:
            raise ValueError("o ID já foi entregue com conteúdo diferente")

def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", required=True)
    parser.add_argument("--state", required=True)
    parser.add_argument("--book", required=True)
    parser.add_argument("--receipts", required=True)
    args = parser.parse_args()
    notifications = json.loads(cli(args.cli, args.state, "outbox"))
    consume(notifications,
            lambda event: deliver_local(args.receipts, args.book, event),
            lambda event_id: cli(args.cli, args.state, "ack", "--id", event_id))
    print(f"Confirmadas {len(notifications)} notificações no destinatário simulado")

if __name__ == "__main__":
    main()
