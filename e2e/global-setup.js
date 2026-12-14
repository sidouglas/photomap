// Build the real binary once per run; every test then spawns it.
const { execFileSync } = require("node:child_process");
const path = require("node:path");

const root = path.resolve(__dirname, "..");
const bin = path.join(__dirname, ".bin", "photomap");

module.exports = async () => {
  execFileSync("go", ["build", "-o", bin, "."], { cwd: root, stdio: "inherit" });
};
module.exports.bin = bin;
