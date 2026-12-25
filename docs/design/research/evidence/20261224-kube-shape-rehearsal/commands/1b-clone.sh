VERSION=v0.1.0-alpha.1
git clone --depth 1 --branch "$VERSION" https://github.com/ginsys/bronzeward/
mkdir openbao-setup
cp bronzeward/deploy/kubernetes/options/openbao-setup/setup.sh openbao-setup/
for i in ingestion compiler metadata executor signer presence orphan-report; do
  cp "bronzeward/fixtures/openbao/policies/bw-$i.hcl" openbao-setup/
done
