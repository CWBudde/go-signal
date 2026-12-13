# Changelog

## [0.4.0](https://github.com/CWBudde/go-signal/compare/v0.3.0...v0.4.0) (2026-12-13)


### ⚠ BREAKING CHANGES

* **import:** account databases upgraded to fork schema v30 are refused by older releases; going back means linking again.
* **import:** the first start migrates account databases to fork schema v29, which older releases refuse to open. To go back, remove the account's local data with this release (`account unlink`) and link again with the older one.
* **import:** the first start migrates account databases to fork schema v28, which older releases refuse to open. To go back, remove the account's local data with this release (`account unlink`) and link again with the older one.

### Features

* allocate durable poll vote counters ([1de06f9](https://github.com/CWBudde/go-signal/commit/1de06f9fe9f094dc2da31007bb9210f0874fa7e4))
* apply incoming identity verification sync ([3984881](https://github.com/CWBudde/go-signal/commit/398488199044dbca052267fb64e64a6bfe588f13))
* cache sticker packs and add MCP sticker tools ([1d22cd0](https://github.com/CWBudde/go-signal/commit/1d22cd047ebc8cfde02a1f1f9ed9bad57e0fb9df))
* **cli:** add offline account import and versioned output ([2089dce](https://github.com/CWBudde/go-signal/commit/2089dce93869953907740d697217bf635d970306))
* **cli:** expose register and verify with private input ([e97fc9c](https://github.com/CWBudde/go-signal/commit/e97fc9c07f5d7c17b9b56c9502439a8d7faf63f9))
* decline PNI group invitations ([f7f60ed](https://github.com/CWBudde/go-signal/commit/f7f60ed9995845a47f3f2b74bc477c1018498e69))
* expose poll operations through MCP and daemon ([177c57c](https://github.com/CWBudde/go-signal/commit/177c57c230ee2d9c69b5e24085c2edced2137125))
* import stopped signal-cli linked accounts offline on Linux ([0bcbe3d](https://github.com/CWBudde/go-signal/commit/0bcbe3d9d8bf296bf6fa40fa90130900696b4f9e))
* **import:** convert protocol state with durable trust and allocators ([712c63d](https://github.com/CWBudde/go-signal/commit/712c63d989a453d9e85eb1ee56125573bae3621d))
* **import:** define offline account import use case ([1e68b5a](https://github.com/CWBudde/go-signal/commit/1e68b5abb95a0174035192603f2bdbd700307ca1))
* **import:** establish durable prekey allocation prerequisites ([1380953](https://github.com/CWBudde/go-signal/commit/1380953b58a08f67dd60194321686378c857dfbe))
* **import:** establish Java protocol compatibility prerequisites ([9ab611c](https://github.com/CWBudde/go-signal/commit/9ab611cbbe474cffce429fe11a6270c582d9e4ac))
* **import:** guard imported privacy decisions ([23c5429](https://github.com/CWBudde/go-signal/commit/23c542973e74f1059da49922dd78b308b4740f4e))
* **import:** preserve supported contacts and privacy decisions ([c06c450](https://github.com/CWBudde/go-signal/commit/c06c4505656558521fc6407821924b16cc426833))
* **import:** publish validated offline conversions recoverably ([476d146](https://github.com/CWBudde/go-signal/commit/476d146340ab44a8a2b906ea09d0e4bcf5a474b6))
* **import:** read stopped source snapshots without mutation ([c8d7c33](https://github.com/CWBudde/go-signal/commit/c8d7c33cb6661ade884a591d78e3413c82b1b60a))
* **import:** resolve storage keys from every source form ([3d3aa76](https://github.com/CWBudde/go-signal/commit/3d3aa7639fd31b2912b43855305ee668cdeccd08))
* **import:** validate stopped account snapshots offline ([79d4175](https://github.com/CWBudde/go-signal/commit/79d4175dd4c008fe8f7f68f6a7a02f97845ebac3))
* **import:** validate the offline source SQL contract ([3b93004](https://github.com/CWBudde/go-signal/commit/3b930040dfacfaa2d186d8f618ff18c90e44f5f2))
* **import:** validate the supported signal-cli source contract ([4cfc732](https://github.com/CWBudde/go-signal/commit/4cfc73290c245a9c43cea6812821bc0886202796))
* persist durable poll projections ([c287765](https://github.com/CWBudde/go-signal/commit/c2877656563c71564826063519d3f268e131e967))
* receive text and media stories ([7b1f010](https://github.com/CWBudde/go-signal/commit/7b1f010e23491b29c2fc09745bdbd1ba1374a4fc))
* reconcile contact storage identity verification ([3a30e8f](https://github.com/CWBudde/go-signal/commit/3a30e8f551e45f60e106bcef45b93642f0404e42))
* refresh QR codes while linking ([480b2ba](https://github.com/CWBudde/go-signal/commit/480b2bae060fefaa72b0c39b821f97882fb62536))
* register and verify a Linux primary Signal device ([8d3d5ef](https://github.com/CWBudde/go-signal/commit/8d3d5efd0437c99e7a9483c766c85d384c4989a6))
* **registration:** frame single-attempt Signal requests ([65cee32](https://github.com/CWBudde/go-signal/commit/65cee3297cf47440adc0601460e50a1477df3072))
* **registration:** freeze ambiguous account creation attempts ([70629f9](https://github.com/CWBudde/go-signal/commit/70629f9cc653bc60d56ae670d16f19bb7754a063))
* **registration:** preserve primary identities and provisioning keys ([95fc5ee](https://github.com/CWBudde/go-signal/commit/95fc5ee2c6cdc78cebe9989f428c0981a8779d5a))
* **registration:** resume authenticated setup and protect primary devices ([907fdca](https://github.com/CWBudde/go-signal/commit/907fdca98866938519d2a110757f43025dff9b36))
* **registration:** resume challenges and verify codes without implicit resends ([6690ab4](https://github.com/CWBudde/go-signal/commit/6690ab4fb72abe2d28361145e6ca977f415838cd))
* **registration:** verify SVR2 policy and checkpoint PIN recovery ([5ead3f7](https://github.com/CWBudde/go-signal/commit/5ead3f7bea27bc89d2e7ba4783b9501bfc4d3a33))
* report PNI group self-membership ([1ce9134](https://github.com/CWBudde/go-signal/commit/1ce91348939df120b2c267566b46b1a3bcf6a993))
* revoke PNI group invitations ([0fbe92b](https://github.com/CWBudde/go-signal/commit/0fbe92bf3a042e293c6047bd05516b80cb9ed1b6))
* send explicit viewed receipts ([7f1b467](https://github.com/CWBudde/go-signal/commit/7f1b46704c3eaeee413e9f4cb9f9bc22934907ca))
* send private stories to synced audiences ([54f3b12](https://github.com/CWBudde/go-signal/commit/54f3b12c4093710138979c071c3b2f197ef3be0e))
* send text and media stories to groups ([02bae86](https://github.com/CWBudde/go-signal/commit/02bae865dc38332fc9b45a5fdcf07fd8fba31be6))
* show copyable timestamps in plain receive output ([0b13f16](https://github.com/CWBudde/go-signal/commit/0b13f1649ea3587306b5b82af640d7c792ebf0de))
* show copyable timestamps in plain receive output ([e9154c0](https://github.com/CWBudde/go-signal/commit/e9154c0b2fd248ec4cb5a1034348f40a06066b6e))
* show last complete account sync ([5c1d9cb](https://github.com/CWBudde/go-signal/commit/5c1d9cbd6b2a450cef70e91b535fc4c129f14a9e))
* **store:** journal primary registration under a stable number lock ([24f637a](https://github.com/CWBudde/go-signal/commit/24f637a4e0d42f2bed6cdde3b6ceb07bf0528860))
* **store:** lock the registry and publish imports recoverably ([e3a2967](https://github.com/CWBudde/go-signal/commit/e3a2967cd3ddeb04049bcc9e5466dcc835fda266))
* **store:** publish confirmed primary devices with generation checks ([0bfb661](https://github.com/CWBudde/go-signal/commit/0bfb661ca8a02ce80d7543d30a195cce24d251d9))
* support PNI identity management ([6e3ce06](https://github.com/CWBudde/go-signal/commit/6e3ce0692b46d7d1e7d356421f1ac0f55d67847b))
* support polls in direct chats ([13fd181](https://github.com/CWBudde/go-signal/commit/13fd1813bb137d95526d23b9ca24a316728ee828))
* support text styles when sending messages ([5e6df28](https://github.com/CWBudde/go-signal/commit/5e6df288ae6d1f6cd5aacc0d8073d7cf20047b1f))
* sync local ACI identity trust with linked devices ([cbc34cd](https://github.com/CWBudde/go-signal/commit/cbc34cd9cfe14dea4916887a3c8d98204d06607c))


### Bug Fixes

* **ci:** satisfy golangci-lint 2.15 checks ([fb772ec](https://github.com/CWBudde/go-signal/commit/fb772ecd80bbe3aad61836cc254beed41e4e5201))
* **cli:** reject write-only registration descriptors before polling ([78ea47b](https://github.com/CWBudde/go-signal/commit/78ea47bcf075e67779409bb361d9a9e360f8efde))
* enforce identity trust for group sender-key sends ([96aa6f1](https://github.com/CWBudde/go-signal/commit/96aa6f160fba2c500ccfcf9ed25be5e64bd50d22))
* flush received message acknowledgements before shutdown ([0f1a11c](https://github.com/CWBudde/go-signal/commit/0f1a11cff33aa3741fa36cc585e3e04395e259d8))
* **import:** pin destination paths and reject unsafe recovery links and invalid records ([94aae1c](https://github.com/CWBudde/go-signal/commit/94aae1c3d76c147fb9b167bb8ed8e447d6cd3e91))
* **import:** require cached contacts to identify each local service ID ([f7f7c8e](https://github.com/CWBudde/go-signal/commit/f7f7c8e1f3ecf38671d04944a658384dede7c435))
* **import:** revalidate source cache during SQL validation ([18e9727](https://github.com/CWBudde/go-signal/commit/18e9727dc3f8b85dd7d616de34171be9d07325ec))
* pin receive key-check lifecycle repair ([51b5ac6](https://github.com/CWBudde/go-signal/commit/51b5ac67056e24084d379f6e38af1045d23a6378))
* pin websocket lifecycle repairs and enforce regressions ([1bbf849](https://github.com/CWBudde/go-signal/commit/1bbf84940b955840477fcdb8ef725c3709334cea))
* pin websocket shutdown race fix and enable race integration ([bed98c0](https://github.com/CWBudde/go-signal/commit/bed98c090e076549faa4dc28862dc401d86a65a4))
* preserve disabled read receipts across restart ([335d68c](https://github.com/CWBudde/go-signal/commit/335d68c1989b73c9886450865d1a831a9b623f13))
* preserve registration retry evidence and reject ambiguous replies ([58331bc](https://github.com/CWBudde/go-signal/commit/58331bc16fa2a49b543a451397b7479edd5671af))
* **registration:** preserve cooldowns and distinguish rejected deliveries ([ed02c8e](https://github.com/CWBudde/go-signal/commit/ed02c8eeb5d76f4e1cde4dbe3586ce0b163698b8))
* **registration:** reject PINs changed by stream-safe normalization ([98bb985](https://github.com/CWBudde/go-signal/commit/98bb985f6c9bb2689f0556c57f3fac22089e14e7))
* **registration:** revalidate published primary material before setup and retirement ([763ab52](https://github.com/CWBudde/go-signal/commit/763ab523ea20637d0d7eef7c5f5ef581b071e8ec))
* **registration:** validate delivery failures and reject invalid null fields ([82cb803](https://github.com/CWBudde/go-signal/commit/82cb8033834fbe4df4c2e49bc79b00933ad27e9f))
* stop receive supervision after key-check logout ([2d662bb](https://github.com/CWBudde/go-signal/commit/2d662bb0b306d552f12561308a7d7878aaa11593))
* **store:** distinguish reimports even when both inode numbers are reused ([7e3e7c1](https://github.com/CWBudde/go-signal/commit/7e3e7c1ac3d87e5566c9fe1da8f756e3b62139bd))
* **store:** retain registration until setup is durably complete ([cf79f32](https://github.com/CWBudde/go-signal/commit/cf79f32bc9bfbaee1c9d8a6fe6c2deeaf2864a69))


### Documentation

* design staged signal-cli account import ([6fd0a73](https://github.com/CWBudde/go-signal/commit/6fd0a731f9eed0d7a0ffe0f35bf3c2b4d35f18b8))
* draft account import converter implementation plan ([0c91708](https://github.com/CWBudde/go-signal/commit/0c9170894a422bd83caa108681fb0aa05e216c3f))
* draft account import privacy guard plan ([f315dc8](https://github.com/CWBudde/go-signal/commit/f315dc82fb0bd218a8049751e51af2ced54eec30))
* draft account import publication plan ([1f49931](https://github.com/CWBudde/go-signal/commit/1f499318c0d7ca2288ac22f9547fda08ca76d9ab))
* **import:** document and record offline converter acceptance ([982f883](https://github.com/CWBudde/go-signal/commit/982f883e20775afcda073e21f6706afd77913535))
* map signal-cli account import compatibility ([37b7d60](https://github.com/CWBudde/go-signal/commit/37b7d60d8e610f8fde937ca84cb27bba68adcd92))
* plan Java account import compatibility ([4b89c4c](https://github.com/CWBudde/go-signal/commit/4b89c4c309579e9d05ea72323156fdd8ab2e400b))
* plan Phase 17 primary registration and record design approval ([545c675](https://github.com/CWBudde/go-signal/commit/545c67567a97752ba0a3dd9ca5f24045735e2352))
* prepare upstream libsignal session clock report ([4f08d8f](https://github.com/CWBudde/go-signal/commit/4f08d8fab079e5098a5b955d0a3a2b2fb676555d))
* record completed account import allocator plan ([b47782f](https://github.com/CWBudde/go-signal/commit/b47782f8adc9593b2624ad5bfee644f617e94f54))
* record completed account import compatibility plan ([3f64265](https://github.com/CWBudde/go-signal/commit/3f642655c451a2e594e1eac8d860a392078a5a22))
* record completed account import privacy plan ([8e77c6a](https://github.com/CWBudde/go-signal/commit/8e77c6a025c63c545cec9ad313958a98b14e28e7))
* record completed account import publication plan ([99a813a](https://github.com/CWBudde/go-signal/commit/99a813a7b7fa561876efbb1dda2854ec36194206))
* record completed account import storage-key plan ([b0334ae](https://github.com/CWBudde/go-signal/commit/b0334aedb1a56f7f69a1c23a9318c2447b5a11f4))
* record completed import source validation ([9d2e4e5](https://github.com/CWBudde/go-signal/commit/9d2e4e564b462c5d4c9b04cbe3137080de9085c6))
* record import plan approval and boundary completion ([f1e4135](https://github.com/CWBudde/go-signal/commit/f1e4135f995d846cb6d6b48b6522aa080f03eb2f))
* record live Ctrl-C ack check on both backends (Phase 11.1) ([966ff3b](https://github.com/CWBudde/go-signal/commit/966ff3b45b26a57e4a7ed3ab181502e1da14bef8))
* record live link lifecycle and devices list results (Phase 11.1) ([78faffd](https://github.com/CWBudde/go-signal/commit/78faffdde3528ba9d014bf6586147289be9870c3))
* record primary registration progress and reconcile verification notes ([a664687](https://github.com/CWBudde/go-signal/commit/a6646879a5d36e5292f61c20c49ff0e54137eddc))
* record upstream session clock report publication ([a474a3d](https://github.com/CWBudde/go-signal/commit/a474a3df9e3da70287771d031c95d47dda52facc))
* remove executed implementation plans ([27e7554](https://github.com/CWBudde/go-signal/commit/27e7554abe7671e0f21a7c4e71e65d2b091b80e5))
* specify resumable primary registration and existing PIN recovery ([aa7224e](https://github.com/CWBudde/go-signal/commit/aa7224e371efc8440c0485454b6aacd6330902a2))
* use a placeholder phone number in the README examples ([8568b2a](https://github.com/CWBudde/go-signal/commit/8568b2ab91754cc1fcfd5d8f31e2d8c3c1ff74d1))
* use a placeholder phone number in the README examples ([1735c5a](https://github.com/CWBudde/go-signal/commit/1735c5ae194193bea4387e49672d18bc9a14bfab))

## [0.3.0](https://github.com/CWBudde/go-signal/compare/v0.2.1...v0.3.0) (2026-10-04)


### Features

* accept own ACI and PNI group invitations ([e1de4e9](https://github.com/CWBudde/go-signal/commit/e1de4e9136915f4822cb2aa51712489d17007e91))
* add group administrator role commands ([07203cb](https://github.com/CWBudde/go-signal/commit/07203cb2897b47760f2e65b3eb7b970fb853ccec))
* add group administrator role commands ([0f9bc86](https://github.com/CWBudde/go-signal/commit/0f9bc86ef531e62f173c0da8a3279ba1be0ecb47))
* add group ban commands ([ff15fbc](https://github.com/CWBudde/go-signal/commit/ff15fbcf3af686d2d35f89e4ac8458647ceb9d07))
* add group ban commands ([9107f14](https://github.com/CWBudde/go-signal/commit/9107f14cbec45132e5764a26bc235d83fa8f49f1))
* add group invite link commands ([4e06f98](https://github.com/CWBudde/go-signal/commit/4e06f98e3e44465512e0d7468ebb22843c9f7ca6))
* add group invite link commands ([2723404](https://github.com/CWBudde/go-signal/commit/2723404388fe72c08e83afc6206fe87acb2806e4))
* add group settings updates ([3127e85](https://github.com/CWBudde/go-signal/commit/3127e8559f23334b3a82db20aad4461ee96309d7))
* add group settings updates ([ecde7d1](https://github.com/CWBudde/go-signal/commit/ecde7d17c242f030a4ec2fd01f19453c2a996590))
* cancel own group join requests ([fb6e082](https://github.com/CWBudde/go-signal/commit/fb6e0826bee33b9b88bbddee8592be7758e7e850))
* **cmd:** accept group invitations ([78a8402](https://github.com/CWBudde/go-signal/commit/78a8402467830725fa6a9eaa3e49757598c138ef))
* **cmd:** cancel group join requests ([bc6ec42](https://github.com/CWBudde/go-signal/commit/bc6ec423901d695a21194b67061c489594f5450b))
* **cmd:** join groups with invite links ([c36ed8b](https://github.com/CWBudde/go-signal/commit/c36ed8bd57c50273f05a1e8c2a8ff4498eda0a72))
* inherit disappearing timers when receiving and sending ([9317138](https://github.com/CWBudde/go-signal/commit/9317138f03fa9f8ef8d993e49304b7bd45b10ad2))
* inherit disappearing-message timers ([766e99f](https://github.com/CWBudde/go-signal/commit/766e99faad851528438b623254ddd14c927c2b28))
* join groups through invite links ([7f7247b](https://github.com/CWBudde/go-signal/commit/7f7247bdbdbf510de040e7602acb5f95d06ab1aa))
* persist direct-chat disappearing timers ([93445bc](https://github.com/CWBudde/go-signal/commit/93445bc55bbdaf26efa59d23fa4cd909deb182a1))
* render mentions and preserve quote mentions ([2af0d90](https://github.com/CWBudde/go-signal/commit/2af0d901080e16ff2460108c8e00a37fd9142a67))
* render mentions and preserve quote mentions ([bd09ca7](https://github.com/CWBudde/go-signal/commit/bd09ca7429d8d145682be1f0501a96fd9b0f84de))
* **signal:** accept own group invitations ([8027ca1](https://github.com/CWBudde/go-signal/commit/8027ca1f9e48bff0e259080acfe977642bc121c8))
* **signal:** cancel own group join requests ([1182d7b](https://github.com/CWBudde/go-signal/commit/1182d7b8b768f2a317312240486458e3a128f63b))
* **signal:** join groups with invite links once ([89f7728](https://github.com/CWBudde/go-signal/commit/89f7728236cce4fd4c7a7d184c55356fba74cf01))
* support group avatar updates ([930de7e](https://github.com/CWBudde/go-signal/commit/930de7e13f65ae8371bd83c69a46442ce8244ef0))
* support group avatar updates ([7f89c0d](https://github.com/CWBudde/go-signal/commit/7f89c0dca3b1b62eab48840fea78af61b3561b28))


### Bug Fixes

* **app:** distinguish join connection failures from submissions ([9ebf6dc](https://github.com/CWBudde/go-signal/commit/9ebf6dc23d0b09108d4d26ca563c9394643f9908))
* **signaltest:** isolate joined group account state ([fcecb2e](https://github.com/CWBudde/go-signal/commit/fcecb2ef051fed10363d394d668dca7a7f282ae3))


### Documentation

* clarify cancellation output and record final review ([b720953](https://github.com/CWBudde/go-signal/commit/b7209534c6e4b1e2f13816d938ac158641e955fb))
* condense PLAN.md to open work ([9e1781d](https://github.com/CWBudde/go-signal/commit/9e1781dcbd0674c8989ad2a2f3cb6f7f4ad31202))
* correct cancellation clarification section ([f16faf8](https://github.com/CWBudde/go-signal/commit/f16faf8b07ff4086ae8e7073cd24e360603c2732))
* design group invitation acceptance ([2a23fed](https://github.com/CWBudde/go-signal/commit/2a23fed25b4ba7f932eb6a4828d95127e44a74ef))
* design invite-link group joining ([2740e8d](https://github.com/CWBudde/go-signal/commit/2740e8ddf33958198eeb5fea9f225560315777d2))
* document invite joins and offline verification ([c2e5e80](https://github.com/CWBudde/go-signal/commit/c2e5e807fced740730487b8c28c4aa75f1c3219d))
* plan disappearing-message timer implementation ([8bfe634](https://github.com/CWBudde/go-signal/commit/8bfe634a0adde8ca7bf4c8d81874a1deb935e6e0))
* plan group invitation acceptance ([09506cc](https://github.com/CWBudde/go-signal/commit/09506cc9d44e81e542e9bde36e7e40968a589550))
* plan group join-request cancellation ([fdc2d8a](https://github.com/CWBudde/go-signal/commit/fdc2d8a9ded94483058cebac97302cef5a6cb655))
* plan invite-link group joining ([293cd3c](https://github.com/CWBudde/go-signal/commit/293cd3c585cdad2839dfda81f694075475a47445))
* record acceptance review and final verification ([cc9fff7](https://github.com/CWBudde/go-signal/commit/cc9fff752be11b45cfbaf4b36d972b1b3c3d7296))
* record cancellation PR publication ([6ddc875](https://github.com/CWBudde/go-signal/commit/6ddc875a844aad4fa546911cc0e74e67f2e604c1))
* record completed invite-join review ([6999c8a](https://github.com/CWBudde/go-signal/commit/6999c8afa665a97d40b82a505c0e2645f6314005))
* record disappearing-message PR publication ([4ce62f6](https://github.com/CWBudde/go-signal/commit/4ce62f6a5a347eef01c48906d3d5924c0a2f7250))
* record final timer reviews and fork provenance ([c18d9bd](https://github.com/CWBudde/go-signal/commit/c18d9bdcbf363ac9225adf70d6e9a3c148a8ca15))
* record group acceptance PR publication ([7cbdd4c](https://github.com/CWBudde/go-signal/commit/7cbdd4c9751b8df70b75cffb35504670cafd9fdd))
* record group settings delivery ([9a22ebe](https://github.com/CWBudde/go-signal/commit/9a22ebea69440a5e3a9b1d39125b40bb5a406e9f))
* record invite-join PR shipping ([9d35b73](https://github.com/CWBudde/go-signal/commit/9d35b736a514855de9a40d75e019131d57ab4dc9))
* record offline timer implementation and deferred acceptance ([87cbaee](https://github.com/CWBudde/go-signal/commit/87cbaeefc50b626e9775106809894bf163e62665))
* record verified group request cancellation ([f34c269](https://github.com/CWBudde/go-signal/commit/f34c26962e349323807cd961e361473dd3f4c0d6))
* specify disappearing-message timer inheritance ([788a698](https://github.com/CWBudde/go-signal/commit/788a6982d47ef49b3368089e56aba807b4143d83))

## [0.2.1](https://github.com/CWBudde/go-signal/compare/v0.2.0...v0.2.1) (2026-10-01)


### Bug Fixes

* **mcp:** keep the panic value out of the client error ([034dfd0](https://github.com/CWBudde/go-signal/commit/034dfd0f29969453666d86623fa3b63aba642502))
* **mcp:** stop doctor from panicking and recover tool panics ([003660b](https://github.com/CWBudde/go-signal/commit/003660b6d043b9b235bb9139b7579cb9f86590cc))
* **mcp:** stop doctor from panicking without a location and recover tool panics ([347b7d6](https://github.com/CWBudde/go-signal/commit/347b7d6475bbb8605ccf9690dfd9e0bad19e9b4c))


### Documentation

* add the go-signal gopher to the README ([0ccd30b](https://github.com/CWBudde/go-signal/commit/0ccd30b6fa339b13317f50ae0b46a52dcec7e422))
* add the go-signal gopher to the README ([0880518](https://github.com/CWBudde/go-signal/commit/0880518ca90d1406cbc067ae63fafc2142c3ffea))

## [0.2.0](https://github.com/CWBudde/go-signal/compare/v0.1.0...v0.2.0) (2026-09-30)


### Features

* add administrator group member removal ([17ad352](https://github.com/CWBudde/go-signal/commit/17ad352b6f1674a7c8242ba78bface5f8ac38b93))
* add authenticated loopback daemon API and SSE ([4290a6a](https://github.com/CWBudde/go-signal/commit/4290a6af367a34fd3ecee7891ce0e6c6a3951a1c))
* add group members and approve join requests ([0869479](https://github.com/CWBudde/go-signal/commit/0869479650b1a7b787cb020eccd127cc384c9945))
* add group members and approve join requests ([69008f5](https://github.com/CWBudde/go-signal/commit/69008f508a065d302a47714e0fd5ef855727a45c))
* add group polls and retained inbox results ([a01d35c](https://github.com/CWBudde/go-signal/commit/a01d35ce434316616b1fc566fda55a986d4ffbd6))
* add group polls and retained inbox results ([a998363](https://github.com/CWBudde/go-signal/commit/a998363bfef5d8465b6bc247da3abeca82d38a7d))
* add group renaming functionality ([925073f](https://github.com/CWBudde/go-signal/commit/925073feac6e45d14d0af2bbebee1883947da97b))
* add local daemon API for scripts and bots ([ac4618f](https://github.com/CWBudde/go-signal/commit/ac4618fe878852ebd8ca45db805fc26875dcfe8d))
* add own-profile text updates ([9542076](https://github.com/CWBudde/go-signal/commit/954207618d97566bf6dbc42000350246eef5a364))
* add own-profile text updates ([dc78406](https://github.com/CWBudde/go-signal/commit/dc78406e68147bfd1cc517253c977ad725ca74ca))
* add regression test for hook queue overflow handling ([c84b15b](https://github.com/CWBudde/go-signal/commit/c84b15be5f0a7662c786a46856eb97f12af604d0))
* groups rename command ([5d34fa9](https://github.com/CWBudde/go-signal/commit/5d34fa9776f5ee2ac68a9272613717dea53fd584))
* implement group creation functionality with CLI and API support ([285903f](https://github.com/CWBudde/go-signal/commit/285903f77f7b93ede60140b0ac9dee15a4c85a8b))
* install with go install; README install and MCP sections ([7e7eca9](https://github.com/CWBudde/go-signal/commit/7e7eca9cfab32a78686b110b435bacf952bc4a9e))
* one-line install script attached to every release ([72cda78](https://github.com/CWBudde/go-signal/commit/72cda785c2eedafd143802d267f332052668b457))
* receive sticker images and send stickers ([f62dc7d](https://github.com/CWBudde/go-signal/commit/f62dc7d400fe269bfa6eb72441f814bd6471677a))
* receive sticker images and send stickers ([1498cff](https://github.com/CWBudde/go-signal/commit/1498cff8517721a64a5a5868dbb46bb078308a6d))


### Bug Fixes

* **app:** bound read receipts and allocate unique send timestamps ([bc47065](https://github.com/CWBudde/go-signal/commit/bc470659c5eaa46555dd2bddd9817f4516aa4e84))


### Documentation

* define own-profile text update design ([a76b6a6](https://github.com/CWBudde/go-signal/commit/a76b6a6741e60d6666892f109d000f5d3ccbeecc))
* plan own-profile text updates ([6364190](https://github.com/CWBudde/go-signal/commit/6364190f2ed9c1c8eb5f5b2f54f0b3dbc9eef5bc))
* record own-profile implementation delivery ([e3f14b8](https://github.com/CWBudde/go-signal/commit/e3f14b821dfcc29971eb16a5cfee66ab80cdc3d9))

## 0.1.0 (2026-09-28)


### ⚠ BREAKING CHANGES

* release binaries use the pure-Go libsignal-go backend instead of libsignal through cgo, and `just build` builds it.
* select the pure-Go backend with the libsignal_go tag

### build

* select the pure-Go backend with the libsignal_go tag ([e149cb9](https://github.com/CWBudde/go-signal/commit/e149cb9c5794fed21774dba738c8c581bc57f8ed))


### Features

* account show, devices list and account unlink with plain/JSON output (Phase 2.4) ([f974c0f](https://github.com/CWBudde/go-signal/commit/f974c0fcc3d06b6d8c38cc9daf79eaa6b47d1c7e))
* add attachment upload functionality and enhance message sending ([1ee51c0](https://github.com/CWBudde/go-signal/commit/1ee51c0b7896dfa15149c8dbfa2f93c055e3d1ef))
* Add CI workflow for building and testing, and update submodule references ([d1bf297](https://github.com/CWBudde/go-signal/commit/d1bf29774a447ca796ce0550173175f64af5e04f))
* Add tests and output formatting for Signal events ([21deaef](https://github.com/CWBudde/go-signal/commit/21deaeff19e9808834d461406bd876f321e2a935))
* contacts list/show/block/unblock and name resolution (Phase 4.1) ([97515a9](https://github.com/CWBudde/go-signal/commit/97515a915baf3cbcd5f6c374aa6aee9f78a90ae8))
* **doctor:** warn on CPUs without AES instructions ([b0d6a58](https://github.com/CWBudde/go-signal/commit/b0d6a58939dfeffbd4782a31eaa70bea6ad805a9))
* download attachments on receive (Phase 3.7) ([6244ce0](https://github.com/CWBudde/go-signal/commit/6244ce0e72ae0dbe5d2871295aff4f89b3aa2b34))
* enhance coverage reporting and improve MCP command structure ([83773fc](https://github.com/CWBudde/go-signal/commit/83773fccca92614d45e2881cb4994cd5f02ec5b3))
* enhance development setup and libsignal integration ([214de50](https://github.com/CWBudde/go-signal/commit/214de50c0bc48ecbb23ae5cc0bbb5303e4f29ef0))
* finish send rich content (Phase 3.4) ([b20061d](https://github.com/CWBudde/go-signal/commit/b20061de798e0dc5c37b6f86a806f08444507353))
* **group-send:** implement endorsements and integration tests for multi-recipient sends ([ae593bb](https://github.com/CWBudde/go-signal/commit/ae593bb3c15ec2f67ded8760a090f84ffa00c936))
* groups list/show/leave (Phase 4.2) ([6e13420](https://github.com/CWBudde/go-signal/commit/6e13420594699c521b47fba6d6eeb5924042216a))
* identities, safety numbers and TOFU trust (Phase 4.3) ([c75f2cb](https://github.com/CWBudde/go-signal/commit/c75f2cb5ce719f029f3de4f231b72b4636cd89e4))
* implement app layer for CLI commands and recipient resolution ([e19b23b](https://github.com/CWBudde/go-signal/commit/e19b23bc7e93555f9d95e9f0d75af32fbdc435c4))
* implement reconnect policy and enhance signal handling ([f80ce9a](https://github.com/CWBudde/go-signal/commit/f80ce9abdc06d08f0d76099c20fc88e413aef2dd))
* Implement send functionality with detailed results and error handling ([5da6f05](https://github.com/CWBudde/go-signal/commit/5da6f05d11383249ed664495153811164fb74045))
* implement unlinked account handling ([92de5dd](https://github.com/CWBudde/go-signal/commit/92de5ddbef7f3e238436563aa45b5bf8d477a272))
* initial sync after linking (Phase 3.9) ([ed08ce1](https://github.com/CWBudde/go-signal/commit/ed08ce1aed7dc2a610cdaf56adbfa9a6c0962086))
* link and receive spike on top of signalmeow (Phase 1.4) ([70c7dfe](https://github.com/CWBudde/go-signal/commit/70c7dfe9efcb0c2ed80b6f44528e94112dc74e93))
* MCP server skeleton with stdio transport (Phase 5.2) ([79c6771](https://github.com/CWBudde/go-signal/commit/79c677124e65b231be5f6d61c8960074db387b34))
* **mcp:** docs/mcp.md and a streamable HTTP transport (PLAN.md 5.6) ([f036c9d](https://github.com/CWBudde/go-signal/commit/f036c9d40efd36e4384f72907f315cf8e62cf0df))
* **mcp:** mcp doctor command and doctor tool for health checks (PLAN.md 5.7) ([eea7ec8](https://github.com/CWBudde/go-signal/commit/eea7ec8d60386044383f8e2334a84791bab59e8f))
* **mcp:** receive messages into an inbox for MCP clients (PLAN.md 5.4) ([1a34b9f](https://github.com/CWBudde/go-signal/commit/1a34b9f72a763a3ef95a60651f297dbab544af57))
* **mcp:** run a program for incoming messages (PLAN.md 5.8) ([aac25ab](https://github.com/CWBudde/go-signal/commit/aac25ab0ab0f7260cbf3760135a375da8013154d))
* **mcp:** run a program for incoming messages (PLAN.md 5.8) ([6d08f54](https://github.com/CWBudde/go-signal/commit/6d08f5417163d07c3b92926ecd634b8aebea46ef))
* **mcp:** write tools with an allowlist, read-only mode and confirmation (PLAN.md 5.5) ([e89728a](https://github.com/CWBudde/go-signal/commit/e89728a6c60d132ad6022769f8cc5e38793e64aa))
* multi-account selection with -a/--account (Phase 2.3) ([dc04402](https://github.com/CWBudde/go-signal/commit/dc044028a1f984226ce8fb55e08ea43dd7b02ac3))
* one-shot receive with idle timeout and --max (Phase 3.6) ([187f02e](https://github.com/CWBudde/go-signal/commit/187f02e59434e59239c8a788516d1770400cb441))
* per-account data-dir layout, permissions and account lock (Phase 2.2) ([eb37570](https://github.com/CWBudde/go-signal/commit/eb3757008637f9d80247920c5f673c752cfe686e))
* purego build tag for a cgo-free backend (PLAN.md 7.1, 7.2) ([64d0460](https://github.com/CWBudde/go-signal/commit/64d04600d7ea908ebd49a80a441236e6c25a3c4f))
* reactions, remote delete and read receipts (Phase 3.8) ([da5e32e](https://github.com/CWBudde/go-signal/commit/da5e32eeaa0c811c7ada5a4fbcd6e9bdc4e49e6e))
* release pipeline, static builds and install docs (Phase 6) ([9ad98b9](https://github.com/CWBudde/go-signal/commit/9ad98b946b14cf1af156b16d621439b9e8e412a2))
* release pipeline, static builds and install docs (PLAN.md Phase 6) ([12b4394](https://github.com/CWBudde/go-signal/commit/12b4394e049fc33ffc83526bcb03ce015438b420))
* release pure-Go binaries (PLAN.md 10.3) ([b24e872](https://github.com/CWBudde/go-signal/commit/b24e8726f3e5af1a865f5e78d84edec196d4ce73))
* remote unlink handling (Phase 2.5) ([5a338c2](https://github.com/CWBudde/go-signal/commit/5a338c2f7837cda05fedc11c31b9ce90a64cb366))
* signal client facade with signalmeow backend and test fake (Phase 2.1) ([e27f646](https://github.com/CWBudde/go-signal/commit/e27f646b38863269646cc751b671f5276025aa22))
* update build constraints for purego compatibility and bump dependencies ([3fa3327](https://github.com/CWBudde/go-signal/commit/3fa33271c3fc022651ef5b302ea15c0fc7734437))
* **version:** report the libsignal-go version in purego builds ([9972b01](https://github.com/CWBudde/go-signal/commit/9972b01bd5482115194c96849a24069502824cac))
* **zkgroup:** implement Phase 8.3 changes and add integration tests ([dadedd4](https://github.com/CWBudde/go-signal/commit/dadedd4b49a86e03287fe5fdeecd237d2ffe14e4))


### Bug Fixes

* address PR review comments ([5832765](https://github.com/CWBudde/go-signal/commit/5832765e163dcc35878864ed72a959f445f754c4))
* **ci:** download mautrix-signal before check-libsignal reads its dir ([6a2ad04](https://github.com/CWBudde/go-signal/commit/6a2ad044e8744196701e2ee64243754e62f5f421))
* **deps:** mautrix-signal purego.8 passes libsignal milliseconds ([4f39517](https://github.com/CWBudde/go-signal/commit/4f39517b8190bcdc6ff62254c9a1027d7410332c))
* identity trust, close ordering and group review findings ([483b4c0](https://github.com/CWBudde/go-signal/commit/483b4c0ae8a08f1a3316efeb4752128770a74c69))
* keep block overrides from outliving the phone's changes ([bac41ea](https://github.com/CWBudde/go-signal/commit/bac41ea761ab3fd88edb0ab3b0a2348237f71ceb))
* **mcp:** check the hook settings in mcp doctor ([2e3561a](https://github.com/CWBudde/go-signal/commit/2e3561afbe0d4c2148a38072c652a58647b78250))
* **mcp:** let shutdown cancel the hook's --hook-from lookup ([27d2afe](https://github.com/CWBudde/go-signal/commit/27d2afe8f7e292096273ae5e2c9d2d850264c69f))
* share cmd test constants between send and receive tests; tick 3.3 in PLAN.md ([c019f9d](https://github.com/CWBudde/go-signal/commit/c019f9d756d6b5c9ad993a1f866e2ba90867cb0a))
* verify stored storage-service data and keep unresolved block overrides ([846db7d](https://github.com/CWBudde/go-signal/commit/846db7dd3c862f5cb4d5555fa4f8f49164d56aa5))


### Documentation

* mark Phase 8.2 zkcredential complete ([59d6afc](https://github.com/CWBudde/go-signal/commit/59d6afc3b1da753c3775a89c55e8447219139ee8))
* record completion of Phase 8.1 poksho ([9688267](https://github.com/CWBudde/go-signal/commit/9688267acdc0371dc49f79f65e4fdbc76d4d5083))
* record Phase 8.2 attribute crypto milestone ([d4e3038](https://github.com/CWBudde/go-signal/commit/d4e303804fe3df6e94f865fd5732fe37899b40b9))
* record Phase 8.2 credential proof milestone ([25132a6](https://github.com/CWBudde/go-signal/commit/25132a6d8aeb8f924153664fdef39cff22e5e423))
* record PLAN.md 10.1 CI done ([4d5057a](https://github.com/CWBudde/go-signal/commit/4d5057aa6106419a56ff1a75fb5de7f2df36713e))
* record PLAN.md 10.2 CT-01 and CT-03 fixed ([c3054ce](https://github.com/CWBudde/go-signal/commit/c3054ce55c5fa84d3bae6e8898b360195661ddca))
* record PLAN.md 10.2 CT-02 fixed ([f01d183](https://github.com/CWBudde/go-signal/commit/f01d183b1939a4b6e7548d9174286159f7b29825))
* record PLAN.md 10.2 fork fuzzing done ([d770284](https://github.com/CWBudde/go-signal/commit/d77028450a37912cbd38c4fa2f93c24676acf9ab))
* record PLAN.md 7.3 items 4 and 5 ([674322a](https://github.com/CWBudde/go-signal/commit/674322aa7b7e38800304ca282b3a29eea6b83f47))
* record PLAN.md 7.3 progress ([aaa3831](https://github.com/CWBudde/go-signal/commit/aaa3831930cfad5aca9e65b43b7ddf3126cb03bf))
* record PLAN.md 9.1 Noise handshakes ([391386e](https://github.com/CWBudde/go-signal/commit/391386e1d5189a04cdc5f24ac301a2c1344c2136))
* record PLAN.md 9.2 item 1 (quote v3, PCK chain, CRLs) ([94e96ed](https://github.com/CWBudde/go-signal/commit/94e96ed00237c67034306dc47d4e999d75770965))
* record PLAN.md 9.2 item 4 (recorded attestation vectors) ([c73e619](https://github.com/CWBudde/go-signal/commit/c73e6193af1d31a509c65d3cdb6b9bb811c8c89e))
* record PLAN.md 9.2 items 2 and 3 (TCB policy, MRENCLAVE, expiry) ([bf871df](https://github.com/CWBudde/go-signal/commit/bf871df9f450afdca85a430a716c7e24d1cd0cab))
* record PLAN.md 9.3 progress (enclave handshake, CDS2 client state) ([7a791b2](https://github.com/CWBudde/go-signal/commit/7a791b28eb893cafb3c46a5da911210de5e9d0bd))
* record PLAN.md 9.4 sweep done and 9.3 shim wiring (purego.5) ([b39e8a9](https://github.com/CWBudde/go-signal/commit/b39e8a95c60da6252d92e0d1838a95c03f3d16df))
* record PLAN.md 9.4 sweep progress (HSM enclave, device transfer) ([64434c5](https://github.com/CWBudde/go-signal/commit/64434c52184b5f6396dd60bc047fa651b8810d6b))
* record the blocking and identity trust decisions in PLAN.md ([0d4ec6b](https://github.com/CWBudde/go-signal/commit/0d4ec6bfcdb48660b5225615dc68a5e93d4f2a12))
* record the fork releases in PLAN.md and docs/dev.md ([b036402](https://github.com/CWBudde/go-signal/commit/b036402347cb0550af91607885f0d303ceb6fdb4))
* split PLAN.md 9.3 client state item into subtasks ([d9fbb9b](https://github.com/CWBudde/go-signal/commit/d9fbb9b02e3b182ba4b3f8f8f4e62e64f3410a49))
* update PLAN.md and add constant-time review documentation ([4813b20](https://github.com/CWBudde/go-signal/commit/4813b20a230d67ff059c4d4aae408233f4aff84d))
