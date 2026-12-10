import { Button } from '@/components/ui/button'
import { Card, CardDescription, CardHeader } from '@/components/ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Download } from 'lucide-react'
import { apiBase } from '@/api'

const readRoutes = [
  ['/health', '健康检查'],
  ['/config', '管理功能是否已配置'],
]
const adminRoutes = [
  ['POST', '/admin/login', '提交管理员密码 { "password": "…" } 并建立会话'],
  ['GET', '/admin/session', '查询当前管理会话'],
  ['POST', '/admin/logout', '结束当前管理会话'],
  ['GET', '/admin/stats', '书源数量、启用状态及分组统计'],
  ['GET', '/admin/sync', 'GitHub 同步状态和历史记录'],
  ['GET', '/admin/source-health', '查询书源健康统计和定时检查状态'],
  ['GET', '/admin/sources', '分页管理书源列表，包含健康状态，额外支持 health 筛选'],
  ['GET', '/admin/sources/{id}', '单个书源及其完整 Legado JSON'],
  ['GET', '/admin/sources/export', '按相同管理筛选条件导出 Legado JSON'],
  ['POST', '/admin/sources', '添加 Legado 书源'],
  ['PUT', '/admin/sources/{id}', '替换完整书源'],
  ['PATCH', '/admin/sources/{id}/enabled', '设置启用状态，传入 {"enabled": true}'],
  ['POST', '/admin/sources/{id}/health/check', '立即检查一个书源，只更新健康标记'],
  ['DELETE', '/admin/sources/{id}', '删除书源'],
  ['POST', '/admin/import', '导入书源数组，可选 overwrite=true'],
  ['POST', '/admin/sync', '从 GitHub 同步最新数据'],
  ['GET', '/admin/accounts', '列出读者账号'],
  ['POST', '/admin/accounts', '创建读者账号'],
  ['PATCH', '/admin/accounts/{username}', '启停读者账号或重置密码'],
]
export default function APIDocs() {
  return <>
    <Card className="doc-panel gap-2" role="region" aria-labelledby="admin-export-heading">
      <h2 className="list-title" id="admin-export-heading">导出 Legado 书源</h2>
      <CardDescription>书源可能包含访问凭据，仅管理员可导出。请下载 JSON 后，在阅读 App 中从本地文件导入。</CardDescription>
      <Button size="sm" asChild variant="secondary" className="mt-0.5 self-start">
        <a href={apiBase + '/admin/sources/export?download=true'}><Download />下载 JSON</a>
      </Button>
    </Card>
    {[{ title: '公开接口', rows: readRoutes.map(([path, label]) => ['GET', path, label]) }, { title: '管理接口', rows: adminRoutes }].map(({ title, rows }) =>
      <Card key={title} className="list-card" role="region" aria-label={title}>
        <CardHeader className="list-heading gap-1.5">
          <h2 className="list-title">{title}</h2>
          {title === '管理接口' && <CardDescription>使用 <code>{apiBase}/admin/login</code> 登录，然后在后续请求中携带登录响应设置的会话 Cookie。</CardDescription>}
        </CardHeader>
        <Table className="source-table api-table" aria-label={title}>
          <TableHeader><TableHead className="api-method-cell">方法</TableHead><TableHead isRowHeader className="api-path-cell">路径</TableHead><TableHead>用途</TableHead></TableHeader>
          <TableBody>
          {rows.map(([method, path, label]) => <TableRow key={path + method} id={path + method}>
            <TableCell className="api-method-cell"><span className="api-method" data-method={method}>{method}</span></TableCell>
            <TableCell className="api-path-cell"><code>{apiBase + path}</code></TableCell><TableCell className="api-description text-muted-foreground">{label}</TableCell>
          </TableRow>)}
        </TableBody></Table>
      </Card>)}
  </>
}
