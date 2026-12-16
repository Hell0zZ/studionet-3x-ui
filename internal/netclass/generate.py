"""Build the IPv4 index from a verified OpenASN openasn.csv.gz release."""
import csv, gzip, hashlib, socket, struct, sys
from pathlib import Path

source = Path(sys.argv[1])
if hashlib.sha256(source.read_bytes()).hexdigest() != 'c9eeca6277a3bc18fdee90feee02c4c7352d282d7809702e9910100722d0e638':
    raise ValueError("Unexpected archive. Review release, checksum and attribution before updating.")
out = bytearray()
previous = None
with gzip.open(source, 'rt', encoding='utf-8') as stream:
    for row in csv.DictReader(stream):
        if row['ip_version'] != '4':
            continue
        lo, hi = (socket.inet_aton(row[k]) for k in ('start_ip','end_ip'))
        if lo > hi or (previous and lo <= previous):
            raise ValueError("Overlapping or unsorted ranges")
        previous = hi
        verdict = row['core_verdict']
        hosting = verdict == 'hosting' or row['category'] == 'hosting' or any(row[k]=='1' for k in ('hosting_extra','datacenter_range','cdn'))
        kind = 1 if hosting else 2 if verdict == 'residential_isp' and row['category']=='isp' else 0
        out.extend(struct.pack('>4s4sIB',lo,hi,int(row['asn'] or 0),kind))
Path(__file__).with_name('ipv4.dat').write_bytes(out)
