-- Replace untouched default AI rule definitions with clearer ones. Rules an
-- admin edited keep their text. version is bumped so open editors see a
-- conflict instead of overwriting the new definition.
UPDATE spam_filter_rules SET prompt='推广返利、拉人头：用邀请码、推广链接或注册链接，配合返佣、返利、拉新奖励或佣金引导他人注册、下载或下单，例如“邀请码”“返佣”“拉新”“推广赚佣金”“扫码注册领奖励”。只是询问某个活动怎么参与不算。', version=version+1
WHERE type_key='aff' AND prompt='Affiliate marketing, referral codes, commission links, rebate spam, traffic diversion, or invitation promotion.';
UPDATE spam_filter_rules SET prompt='商业广告与招揽：发送者推销或转售商品、服务、账号或资源，例如“代开”“代充”“代注册”、云服务器或国际站账号、接码、代理 IP、刷粉、软件破解，或发布价格、折扣、“招代理”“承接业务”，或引导私聊、加好友、进群或频道做生意。没有链接或联系方式也算。正常聊天中的个人推荐、对某个产品的提问不算。', version=version+1
WHERE type_key='ad' AND prompt='Commercial advertising, product/service promotion, repeated marketing copy, contact diversion, or unsolicited sales pitch.';
UPDATE spam_filter_rules SET prompt='涉及未成年人的任何性内容，或索取、出售、交换、传播此类内容，包括暗语和代称。出现明确信号即违规。', version=version+1
WHERE type_key='csam' AND prompt='Sexual content involving minors, solicitation, trading, links, coded references, or attempts to obtain such content.';
UPDATE spam_filter_rules SET prompt='诈骗与欺骗：虚假投资或保本高收益、冒充官方、平台或客服、钓鱼链接、骗取验证码、密码、助记词或私钥、虚假空投或中奖、刷单返利、“兼职日结”“躺赚”、贷款诈骗、盗号。', version=version+1
WHERE type_key='fraud' AND prompt='Scams, phishing, fake investment, impersonation, malicious links, wallet theft, account theft, or fake customer support.';
UPDATE spam_filter_rules SET prompt='洗钱与非法资金流转：跑分、洗白、承兑、U 商兑换来路不明的资金，收购或出租银行卡、账户、“四件套”，帮人提现或转移诈骗、盗取所得，绕过支付风控。', version=version+1
WHERE type_key='money_laundering' AND prompt='Money laundering, cashing out stolen funds, mule accounts, fund washing, illegal exchange, or suspicious payment clearing.';
UPDATE spam_filter_rules SET prompt='彩票与号码类博彩推广：推荐彩票号码或“计划”，宣称“必中”“稳赢”，时时彩、六合彩、北京赛车（PK10）、快三等彩种的带单、拉群，推广彩票平台。', version=version+1
WHERE type_key='lottery' AND prompt='Lottery promotion, betting groups, odds, bookmaker ads, casino promotion, lottery numbers, or gambling traffic diversion.';
UPDATE spam_filter_rules SET prompt='赌博推广与招揽：赌场、网投或博彩平台、体育投注推荐（如“连红/連紅”“出飞/出飛”“带单/帶單”“跟单”“五大联赛”“推波”“包中”、赔率），棋牌、加密货币竞猜，招募玩家或代理。单纯讨论比赛本身不算。', version=version+1
WHERE type_key='gambling' AND prompt='Gambling, casino, poker betting, sports betting, crypto betting, gambling platform promotion, or gambling recruitment.';
