# REL-017 · Linux 普通文件编辑扫尾

基线 92715a3，固定原版 DC v0.3.5 d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b；原版 src/tools/edit.ts → filesystem.writeFile → src/utils/files/text.ts 普通文本使用 fs.writeFile。Go 仍按既有任务要求保留同父目录原子替换及失败保护。

- 删除标准 Linux 普通权限三值白名单及所有扩展属性一律拒绝的历史规则。直接复用现有 x/sys/unix 原生 fd xattr 与 os.File Chown/Chmod；内核校验 ACL，不新增元数据解析器或外部运行时。临时文件完成写入后才复制原件元数据（原文件描述符保持打开），核对模式、属主/组、属性字节，失败原件不变；不按文件名重新打开授权范围之外的路径。继承的多余 ACL/属性不静默留下。Android 专项未改。
- 特权执行位、文件 capability/内容签名不在普通文件元数据复制范围，不能把授权写入变成重新签署或恢复特权。原子替换不能保持多个硬链接指向同一 inode，原有拒绝仍留作明确的行为差异；未擅自改为非原子写，也不声称与 DC 完全等价。
- Linux 新测试以实际 kernel POSIX ACL xattr 和 user xattr 验证 0600/0640/0644/0664/0700/0755，成功后 mode/uid/gid/ACL/xattr/字节，次数不符和 fuzzy 建议保持原件；实际关闭文件描述符造成的元数据失败、短写、取消均验证不发布且无残留。原本拒绝普通权限和 xattr 的测试改为更强的成功/保留断言；硬链接、特权文件的失败断言保留。
- Mac Go 1.27.5 darwin/arm64：linux/amd64 的 localfs、dcgrant test binary，linux/arm64 的 CLI，windows/amd64 localfs test binary（CGO=0）编译通过；go test -race -count=1 ./internal/localfs/... ./internal/localprovider 三包 PASS（3.633s/27.373s/19.320s），日志 /tmp/rel017-sweep-mac.log。Linux ACL/扩展属性原生运行由本提交 CI 复验，尚未将交叉编译写作通过。
