# 兼容转发：唯一构建入口已收敛到仓库根目录 build.sh / build.cmd。
# make build/dist/test/race/vet/check 均映射到对应脚本指令。
.PHONY: build dist test race vet check clean

build:
	../build.sh dev

dist:
	../build.sh deploy

test:
	cd .. && ./build.sh all

race:
	go test -race ./...

vet:
	go vet ./...

check: vet test race

clean:
	../build.sh clean
