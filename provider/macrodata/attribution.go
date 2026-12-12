package macrodata

// attribution 定义逐序列的发布/编制机构、分发平台、官方说明页及版权与引用声明，
// 使消费端在剥离 Dataset.Original 后仍能完整还原真实来源署名与使用限制。
type attribution struct {
	publisher   string
	distributor string
	sourceURL   string
	copyright   string
}

func (a attribution) apply(s Series) Series {
	s.Publisher = a.publisher
	s.Distributor = a.distributor
	s.SourceURL = a.sourceURL
	s.Copyright = a.copyright
	return s
}

const (
	// 国内统计与金融监管机构
	publisherNBS       = "国家统计局"
	publisherPBC       = "中国人民银行"
	publisherPBCOMO    = "中国人民银行公开市场业务操作室"
	publisherNIFC      = "全国银行间同业拆借中心"
	publisherChinaBond = "中央国债登记结算有限责任公司（中债）"
	publisherMOF       = "财政部"
	publisherCustoms   = "海关总署"
	publisherMOFCOM    = "商务部"
	publisherNEA       = "国家能源局"

	distributorChinaMoney = "中国货币网"
	distributorMOFCOMData = "商务部数据中心"
	distributorMOFCOMCIPA = "商务部投资促进事务局"

	// 美国统计、货币当局、财政与行业机构
	publisherBLS         = "美国劳工统计局（BLS）"
	publisherBEA         = "美国经济分析局（BEA）"
	publisherCensus      = "美国人口普查局（U.S. Census Bureau）"
	publisherCensusHUD   = "美国人口普查局（U.S. Census Bureau）、美国住房和城市发展部（HUD）"
	publisherCensusBEA   = "美国人口普查局（U.S. Census Bureau）、美国经济分析局（BEA）"
	publisherDOLETA      = "美国劳工部就业与培训管理局（DOL/ETA）"
	publisherFedBoard    = "美国联邦储备委员会（Federal Reserve Board）"
	publisherNYFed       = "纽约联邦储备银行（NY Fed）"
	publisherFHFA        = "美国联邦住房金融局（FHFA）"
	publisherNAR         = "全美房地产经纪人协会（National Association of Realtors, NAR）"
	publisherTreasuryBFS = "美国财政部财政服务局（Bureau of the Fiscal Service）"
	publisherUSTreasury  = "美国财政部（U.S. Department of the Treasury）"

	distributorFRED        = "圣路易斯联储 FRED"
	distributorPhillyRTDSM = "费城联邦储备银行实时数据集（Philadelphia Fed RTDSM）"

	// 版权、使用条款与引用声明（经逐源核对）
	copyrightNBS              = "国家统计局公开统计数据；引用须注明来源为国家统计局（www.stats.gov.cn），不得曲解或修改原意。"
	copyrightPBC              = "中国人民银行公开统计与政策公告；引用须注明来源为中国人民银行（www.pbc.gov.cn）。"
	copyrightLPR              = "中国人民银行授权全国银行间同业拆借中心公布；引用须注明来源，未经书面授权不得擅自用于商业再分发。"
	copyrightOMOChinaMoney    = "中国人民银行公开市场业务操作室公告，承载于中国货币网（www.chinamoney.com.cn）；引用须注明发布机构与来源，未经授权不得商业转载。"
	copyrightChinaBond        = "版权归中债金融估值中心有限公司所有；仅供非商业参考，未经书面授权不得用于商业用途、指数编制或衍生品开发。"
	copyrightMOF              = "财政部公开统计发布；引用须注明来源为中华人民共和国财政部（www.mof.gov.cn）。"
	copyrightCustomsViaMOFCOM = "海关总署公开统计数据（经商务部站点转发）；引用须注明数据编制机构为海关总署及相应转发来源。"
	copyrightMOFCOM           = "商务部公开统计数据；引用须注明来源为中华人民共和国商务部（data.mofcom.gov.cn）。"
	copyrightNEA              = "国家能源局公开统计发布；引用须注明来源为国家能源局（www.nea.gov.cn）。"
	copyrightPublicDomain     = "Public Domain: Citation Requested"
	copyrightBLS              = "Public Domain: Citation Requested. BLS.gov cannot vouch for the data or analyses derived from these data after the data have been retrieved from BLS.gov."
	copyrightBLSViaRTDSM      = "BLS original values are Public Domain: Citation Requested. Release vintages compiled by the Federal Reserve Bank of Philadelphia Real-Time Data Set for Macroeconomists; cite Croushore and Stark (2001), Journal of Econometrics 105."
	copyrightNYFed            = "© Federal Reserve Bank of New York. Content from the New York Fed subject to the Terms of Use at newyorkfed.org."
	copyrightNAR              = "Copyright, 2016, National Association of Realtors. FRED: Reprinted with permission. Copyrighted: Citation Required."
)

var (
	// CN: 国家统计局
	attrNBSData     = attribution{publisher: publisherNBS, sourceURL: "https://data.stats.gov.cn/", copyright: copyrightNBS}
	attrNBSReleases = attribution{publisher: publisherNBS, sourceURL: "https://www.stats.gov.cn/sj/zxfb/", copyright: copyrightNBS}

	// CN: 人民银行、同业拆借中心、中国货币网、中债
	attrPBCReport          = attribution{publisher: publisherPBC, sourceURL: "https://www.pbc.gov.cn/diaochatongjisi/116219/116225/index.html", copyright: copyrightPBC}
	attrPBCMPR             = attribution{publisher: publisherPBC, sourceURL: "https://www.pbc.gov.cn/zhengcehuobisi/125207/125227/125957/index.html", copyright: copyrightPBC}
	attrPBCStats           = attribution{publisher: publisherPBC, sourceURL: "https://www.pbc.gov.cn/diaochatongjisi/116219/116319/index.html", copyright: copyrightPBC}
	attrLPR                = attribution{publisher: publisherNIFC, distributor: publisherPBC, sourceURL: "https://www.pbc.gov.cn/zhengcehuobisi/125207/125213/125440/3876551/index.html", copyright: copyrightLPR}
	attrReverseRepo        = attribution{publisher: publisherPBC, sourceURL: "https://www.pbc.gov.cn/zhengcehuobisi/125207/125213/125431/125469/index.html", copyright: copyrightPBC}
	attrReverseRepoHistory = attribution{publisher: publisherPBCOMO, distributor: distributorChinaMoney, sourceURL: "https://www.chinamoney.com.cn/chinese/scggyhywgg/", copyright: copyrightOMOChinaMoney}
	attrRRR                = attribution{publisher: publisherPBC, sourceURL: "https://www.pbc.gov.cn/goutongjiaoliu/113456/113469/index.html", copyright: copyrightPBC}
	attrChinaBond          = attribution{publisher: publisherChinaBond, sourceURL: "https://yield.chinabond.com.cn/", copyright: copyrightChinaBond}

	// CN: 财政部、海关总署（商务部托管）、商务部
	attrMOF            = attribution{publisher: publisherMOF, sourceURL: "https://www.mof.gov.cn/zhengwuxinxi/redianzhuanti/quanguocaizhengshouzhiqingkuang/", copyright: copyrightMOF}
	attrCustomsCNY     = attribution{publisher: publisherCustoms, distributor: distributorMOFCOMCIPA, sourceURL: "https://fdi.mofcom.gov.cn/come-datatongji-con.html", copyright: copyrightCustomsViaMOFCOM}
	attrCustomsUSD     = attribution{publisher: publisherCustoms, distributor: distributorMOFCOMData, sourceURL: "https://data.mofcom.gov.cn/hwmy/imexmonth.shtml", copyright: copyrightCustomsViaMOFCOM}
	attrCustomsPartUSD = attribution{publisher: publisherCustoms, distributor: distributorMOFCOMData, sourceURL: "https://data.mofcom.gov.cn/hwmy/imexCountry.shtml", copyright: copyrightCustomsViaMOFCOM}
	attrMOFCOMServices = attribution{publisher: publisherMOFCOM, sourceURL: "https://data.mofcom.gov.cn/fwmy/monthly.shtml", copyright: copyrightMOFCOM}
	attrNEA            = attribution{publisher: publisherNEA, sourceURL: "https://www.nea.gov.cn/xwfb/index.htm", copyright: copyrightNEA}

	// US: BLS 直连
	attrBLSCPI = attribution{publisher: publisherBLS, sourceURL: "https://www.bls.gov/cpi/", copyright: copyrightBLS}
	attrBLSCES = attribution{publisher: publisherBLS, sourceURL: "https://www.bls.gov/ces/", copyright: copyrightBLS}
	attrBLSCPS = attribution{publisher: publisherBLS, sourceURL: "https://www.bls.gov/cps/", copyright: copyrightBLS}

	// US: BLS历次公布值，经费城联储RTDSM整理分发
	attrBLSCESReleases = attribution{publisher: publisherBLS, distributor: distributorPhillyRTDSM, sourceURL: "https://www.philadelphiafed.org/surveys-and-data/real-time-data-research/employ", copyright: copyrightBLSViaRTDSM}

	// US: FRED 分发（保留真实编制机构与官方说明页）
	attrUSGDP                 = attribution{publisher: publisherBEA, distributor: distributorFRED, sourceURL: "https://www.bea.gov/data/gdp/gross-domestic-product", copyright: copyrightPublicDomain}
	attrUSPCE                 = attribution{publisher: publisherBEA, distributor: distributorFRED, sourceURL: "https://www.bea.gov/data/personal-consumption-expenditures-price-index", copyright: copyrightPublicDomain}
	attrUSRealPCE             = attribution{publisher: publisherBEA, distributor: distributorFRED, sourceURL: "https://www.bea.gov/data/consumer-spending/main", copyright: copyrightPublicDomain}
	attrUSRealIncome          = attribution{publisher: publisherBEA, distributor: distributorFRED, sourceURL: "https://www.bea.gov/data/income-saving/personal-income", copyright: copyrightPublicDomain}
	attrUSEquipmentInvestment = attribution{publisher: publisherBEA, distributor: distributorFRED, sourceURL: "https://www.bea.gov/resources/methodologies/nipa-handbook/pdf/chapter-06.pdf", copyright: copyrightPublicDomain}
	attrUSCorporateProfits    = attribution{publisher: publisherBEA, distributor: distributorFRED, sourceURL: "https://www.bea.gov/resources/methodologies/nipa-handbook/pdf/chapter-13.pdf", copyright: copyrightPublicDomain}
	attrUSRealTrade           = attribution{publisher: publisherBEA, distributor: distributorFRED, sourceURL: "https://www.bea.gov/resources/methodologies/nipa-handbook/pdf/chapter-08.pdf", copyright: copyrightPublicDomain}
	attrUSTrade               = attribution{publisher: publisherCensusBEA, distributor: distributorFRED, sourceURL: "https://www.bea.gov/data/intl-trade-investment/international-trade-goods-and-services", copyright: copyrightPublicDomain}
	attrUSInventories         = attribution{publisher: publisherCensus, distributor: distributorFRED, sourceURL: "https://www.census.gov/mtis/", copyright: copyrightPublicDomain}
	attrUSNewOrders           = attribution{publisher: publisherCensus, distributor: distributorFRED, sourceURL: "https://www.census.gov/manufacturing/m3/definitions/index.html", copyright: copyrightPublicDomain}
	attrUSHousingStarts       = attribution{publisher: publisherCensusHUD, distributor: distributorFRED, sourceURL: "https://www.census.gov/construction/nrc/index.html", copyright: copyrightPublicDomain}
	attrUSNewHomeSales        = attribution{publisher: publisherCensusHUD, distributor: distributorFRED, sourceURL: "https://www.census.gov/construction/nrs/", copyright: copyrightPublicDomain}
	attrUSExistingHomeSales   = attribution{publisher: publisherNAR, distributor: distributorFRED, sourceURL: "https://www.nar.realtor/research-and-statistics/housing-statistics/existing-home-sales", copyright: copyrightNAR}
	attrUSHousePrice          = attribution{publisher: publisherFHFA, distributor: distributorFRED, sourceURL: "https://www.fhfa.gov/data/hpi", copyright: copyrightPublicDomain}
	attrUSClaims              = attribution{publisher: publisherDOLETA, distributor: distributorFRED, sourceURL: "https://oui.doleta.gov/unemploy/claims.asp", copyright: copyrightPublicDomain}
	attrUSProduction          = attribution{publisher: publisherFedBoard, distributor: distributorFRED, sourceURL: "https://www.federalreserve.gov/releases/g17/", copyright: copyrightPublicDomain}
	attrUSMoney               = attribution{publisher: publisherFedBoard, distributor: distributorFRED, sourceURL: "https://www.federalreserve.gov/releases/h6/", copyright: copyrightPublicDomain}
	attrUSBankCredit          = attribution{publisher: publisherFedBoard, distributor: distributorFRED, sourceURL: "https://www.federalreserve.gov/releases/h8/about.htm", copyright: copyrightPublicDomain}
	attrUSLendingStandards    = attribution{publisher: publisherFedBoard, distributor: distributorFRED, sourceURL: "https://www.federalreserve.gov/data/sloos.htm", copyright: copyrightPublicDomain}
	attrUSDebtService         = attribution{publisher: publisherFedBoard, distributor: distributorFRED, sourceURL: "https://www.federalreserve.gov/releases/dsr/about.htm", copyright: copyrightPublicDomain}
	attrUSFiscal              = attribution{publisher: publisherTreasuryBFS, distributor: distributorFRED, sourceURL: "https://fiscaldata.treasury.gov/datasets/monthly-treasury-statement/", copyright: copyrightPublicDomain}

	// US: 美联储委员会、纽约联储、美国财政部直连
	attrUSTargetRate = attribution{publisher: publisherFedBoard, sourceURL: "https://www.federalreserve.gov/monetarypolicy/openmarket.htm", copyright: copyrightPublicDomain}
	attrUSEFFR       = attribution{publisher: publisherNYFed, sourceURL: "https://www.newyorkfed.org/markets/reference-rates/effr", copyright: copyrightNYFed}
	attrUSDTS        = attribution{publisher: publisherTreasuryBFS, sourceURL: "https://fiscaldata.treasury.gov/datasets/daily-treasury-statement/", copyright: copyrightPublicDomain}
	attrUSAuctions   = attribution{publisher: publisherTreasuryBFS, sourceURL: "https://fiscaldata.treasury.gov/datasets/treasury-securities-auctions-data/", copyright: copyrightPublicDomain}
	attrUSTreasury   = attribution{publisher: publisherUSTreasury, sourceURL: "https://home.treasury.gov/policy-issues/financing-the-government/interest-rate-statistics", copyright: copyrightPublicDomain}
)
