export function macDmgChecksums(version, checksums) {
  const rows = checksums.split(/\r?\n/).map(line => line.trim().split(/[ \t]+/));
  function digest(arch) {
    const name = `wzyrm_${version}_${arch}.dmg`;
    const matches = rows.filter(([, file]) => file === name || file === '*' + name);
    if (matches.length !== 1 || matches[0].length !== 2 || !/^[a-f0-9]{64}$/i.test(matches[0][0])) {
      throw new Error('Missing, duplicate or invalid checksum for ' + name);
    }
    return matches[0][0].toLowerCase();
  }
  return { arm: digest('aarch64'), intel: digest('x64') };
}
