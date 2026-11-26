import { releaseConfig } from '../../ui/scripts/release.mjs';

try {
  const [channel, input, pr, ...extra] = process.argv.slice(2);
  if (extra.length || (channel !== 'pr' && pr !== undefined)) throw new Error('Unexpected version arguments');
  let version; let uiVersion;
  if (channel === 'release') {
    if (!/^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/.test(input ?? '')) throw new Error('Release channel requires a stable release tag');
    uiVersion = releaseConfig(input).version;
    version = input;
  } else if (channel === 'nightly' || channel === 'pr') {
    if (!/^[a-f0-9]{7,40}$/.test(input ?? '')) throw new Error('Expected a lowercase commit SHA (7 to 40 hex digits)');
    // Prefixing the SHA avoids numeric SemVer identifiers with leading zeroes.
    const sha = /^\d+$/.test(input) ? `g${input}` : input;
    if (channel === 'pr') {
      if (!/^[1-9]\d*$/.test(pr ?? '')) throw new Error('Expected a positive PR number');
      version = `pr-${pr}-${input}`;
      uiVersion = `0.0.0-pr.${pr}.${sha}`;
    } else {
      if (pr !== undefined) throw new Error('Unexpected PR number');
      version = `nightly-${input}`;
      uiVersion = `0.0.0-nightly.${sha}`;
    }
  } else throw new Error('Expected channel release, nightly or pr');
  console.log(`version=${version}\nui-version=${uiVersion}`);
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
}
