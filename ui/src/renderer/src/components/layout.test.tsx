// layout 组件契约测试（§12.10 B 表：Grid/Row/Col/Panel）。
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import { render } from '@testing-library/react'
import { Grid, Row, Col, Panel } from './index'

describe('布局组件（B 表）', () => {
  it('Grid/Row/Col/Panel 类名契约', () => {
    const { container } = render(
      <Panel>
        <Grid>
          <Row>A</Row>
          <Col>B</Col>
        </Grid>
      </Panel>,
    )
    for (const cls of ['.panel', '.grid', '.row', '.col']) {
      expect(container.querySelector(cls)).toBeTruthy()
    }
  })
})
