export type RecommendationChannel = 'male' | 'female'

type BookRecommendation = {
  title: string
  author: string
  category: string
  blurb: string
}

// Editorial picks, not a live chart. The home page searches the reader's own
// sources on demand; this list does not assert that any title is available.
export const recommendations: Record<RecommendationChannel, readonly BookRecommendation[]> = {
  male: [
    { title: '诡秘之主', author: '爱潜水的乌贼', category: '蒸汽奇幻', blurb: '煤气灯下，克莱恩一边追查自己的来历，一边摸索超凡世界的规则。' },
    { title: '庆余年', author: '猫腻', category: '架空历史', blurb: '范闲从澹州走进京都，离自己的身世越近，也越难置身权力之外。' },
    { title: '凡人修仙传', author: '忘语', category: '仙侠', blurb: '出身平凡的韩立，靠谨慎和耐心在修仙界一步步站稳脚跟。' },
    { title: '全职高手', author: '蝴蝶蓝', category: '电竞', blurb: '离开职业赛场的叶修从新区重新起步，组起一支自己的战队。' },
    { title: '深空彼岸', author: '辰东', category: '未来玄幻', blurb: '当人类走向星际，王煊仍在追问日渐式微的旧术能通往哪里。' },
    { title: '大王饶命', author: '会说话的肘子', category: '都市异能', blurb: '灵气复苏后，吕树发现自己能靠别人的负面情绪变强，嘴上顿时有了用武之地。' },
  ],
  female: [
    { title: '知否知否应是绿肥红瘦', author: '关心则乱', category: '古代言情', blurb: '盛明兰在大家族的礼法和人情之间，慢慢争取替自己做主的机会。' },
    { title: '你是我的荣耀', author: '顾漫', category: '现代言情', blurb: '一场游戏让乔晶晶与旧同学于途重逢，也让两人谈起各自没放下的梦想。' },
    { title: '西出玉门', author: '尾鱼', category: '边地奇谭', blurb: '叶流西与昌东深入戈壁，去找一段过去，也找一桩旧事的真相。' },
    { title: '长相思', author: '桐华', category: '神话幻想', blurb: '流落在外的小夭隐居清水镇，一场相遇让她重新面对自己的身份。' },
    { title: '开端', author: '祈祷君', category: '循环悬疑', blurb: '同一辆公交车反复驶向同一个结局，两个乘客得在下一次循环前找出原因。' },
    { title: '凤囚凰', author: '天衣有风', category: '穿越权谋', blurb: '意外成为山阴公主的楚玉，要在一个处处受制的身份里找到自己的出路。' },
  ],
}
