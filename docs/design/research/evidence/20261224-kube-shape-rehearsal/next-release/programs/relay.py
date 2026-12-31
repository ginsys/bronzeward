"""A TCP relay in front of one machine's Talos API, for an apply that is in flight.

relay.py LISTEN_IP PORT TARGET_IP ARM_FILE [BYTES]. While ARM_FILE exists, a connection that has sent
the machine more than BYTES since the machine last answered (an apply request does, a read does not)
gets nothing back until the file is gone. The request itself passes. Each answer's preceding byte
count over 1000 is logged, which is how BYTES was chosen.
"""

import datetime
import pathlib
import socket
import sys
import threading
import time

listen_ip, port, target_ip = sys.argv[1], int(sys.argv[2]), sys.argv[3]
arm = pathlib.Path(sys.argv[4])
threshold = int(sys.argv[5]) if len(sys.argv) > 5 else 8000


def say(text):
    print(f"{datetime.datetime.now(datetime.UTC):%H:%M:%S} {text}", flush=True)


def pump(src, dst, sent, to_machine, name):
    try:
        while data := src.recv(65536):
            if to_machine:
                sent[0] += len(data)
            else:
                if sent[0] > 1000:
                    say(f"{name}: answer after {sent[0]} bytes")
                if arm.exists() and sent[0] > threshold:
                    say(f"{name}: holding the answer, {sent[0]} bytes went to the machine")
                    while arm.exists():
                        time.sleep(0.1)
                    say(f"{name}: released")
                sent[0] = 0
            dst.sendall(data)
        dst.shutdown(socket.SHUT_WR)
    except OSError as err:
        say(f"{name}: {'to' if to_machine else 'from'} the machine ended: {type(err).__name__}")


def main():
    server = socket.create_server((listen_ip, port))
    say(f"listening on {listen_ip}:{port}")
    while True:
        client, peer = server.accept()
        machine = socket.create_connection((target_ip, 50000), timeout=10)
        machine.settimeout(None)
        sent = [0]
        name = f"connection from {peer[0]}:{peer[1]}"
        for src, dst, to_machine in ((client, machine, True), (machine, client, False)):
            threading.Thread(target=pump, args=(src, dst, sent, to_machine, name), daemon=True).start()


main()
